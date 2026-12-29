package main

import (
	"encoding/json"
	"fmt"
	goversion "go/version"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"

	"golang.org/x/mod/modfile"
)

const minimumGo = "go1.26.0"

type systemResult struct {
	HFPath      string `json:"hf_path"`
	HFVersion   string `json:"hf_version"`
	HFModule    string `json:"hf_module"`
	HFSource    string `json:"hf_source"`
	HFGoVersion string `json:"hf_go_version"`
	GoPath      string `json:"go_path"`
	GoRoot      string `json:"go_root"`
	GoVersion   string `json:"go_version"`
	Workspace   string `json:"workspace"`
}

// The launcher on PATH may switch toolchains. Ask it which toolchain and
// workspace it actually selected. Avoid reading proxy settings or HF config.
func (o *projectOutput) system() error {
	result := systemResult{HFVersion: cliVersion(), HFGoVersion: runtime.Version(), HFSource: "unknown"}
	var err error
	result.HFPath, err = os.Executable()
	if err != nil {
		return diagnostic("hf_unavailable", "Cannot locate the running hf.", "Check the installation and PATH.", nil)
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		result.HFModule = info.Main.Path
		switch {
		case info.Main.Replace != nil:
			result.HFSource = "replacement"
		case info.Main.Sum != "":
			result.HFSource = "module"
		case info.Main.Path != "":
			result.HFSource = "source"
		}
	}
	result.GoPath, err = exec.LookPath("go")
	if err != nil {
		return diagnostic("go_unavailable", "Go was not found.", "Install Go 1.26.0 or newer and check PATH.", nil)
	}
	raw, err := goOutput(".", "env", "-json", "GOVERSION", "GOROOT", "GOWORK")
	var env struct{ GOVERSION, GOROOT, GOWORK string }
	if err != nil || json.Unmarshal(raw, &env) != nil || env.GOVERSION == "" || env.GOROOT == "" {
		return diagnostic("go_unavailable", "Cannot query the selected Go toolchain.", "Check GOTOOLCHAIN, GOWORK and the Go installation.", nil)
	}
	if goversion.Compare(env.GOVERSION, minimumGo) < 0 {
		return diagnostic("go_incompatible", "HF requires Go 1.26.0 or newer.", "Select a supported Go toolchain.", nil)
	}
	result.GoVersion, result.GoRoot, result.Workspace = env.GOVERSION, env.GOROOT, env.GOWORK
	switch env.GOWORK {
	case "":
		result.Workspace = "none"
	case "off":
	default:
		path, err := filepath.EvalSymlinks(env.GOWORK)
		if err != nil {
			return diagnostic("invalid_workspace", "Cannot locate go.work.", "Check GOWORK or disable workspace mode with GOWORK=off.", nil)
		}
		work, err := readDependency(path)
		if err != nil || !work.exists {
			return diagnostic("invalid_workspace", "Cannot read go.work.", "Check GOWORK or disable workspace mode with GOWORK=off.", nil)
		}
		file, err := modfile.ParseWork("go.work", work.data, nil)
		if err != nil {
			return diagnostic("invalid_workspace", "Invalid go.work.", "Check the selected workspace file.", nil)
		}
		if file.Go != nil && goversion.Compare(env.GOVERSION, "go"+file.Go.Version) < 0 {
			return diagnostic("go_incompatible", "The workspace requires a newer Go toolchain.", "Select a Go version that satisfies go.work.", nil)
		}
	}
	o.data = result
	_, err = fmt.Fprintf(o.text, "%s\nhf path: %s\nhf source: %s %s\ngo: %s (%s)\nGOROOT: %s\nworkspace: %s\n",
		versionString(), result.HFPath, result.HFModule, result.HFSource, result.GoVersion, result.GoPath, result.GoRoot, result.Workspace)
	return err
}
