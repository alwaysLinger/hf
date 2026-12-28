package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	bundle "github.com/hyperf/hf/src"
	"github.com/hyperf/hf/src/internal/compiler"
	"golang.org/x/mod/modfile"
)

// The nearest Go module owns the search, even if it is not an HF application.
func nearestModule(start string) (string, *modfile.File, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", nil, err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return "", nil, err
	}
	if info, err := os.Stat(dir); err != nil {
		return "", nil, err
	} else if !info.IsDir() {
		return "", nil, fmt.Errorf("expected a directory: %s", dir)
	}
	for {
		file := filepath.Join(dir, "go.mod")
		dep, err := readDependency(file)
		if err != nil {
			return "", nil, err
		}
		if dep.exists {
			mod, err := modfile.Parse(file, dep.data, nil)
			if err != nil || mod.Module == nil {
				return "", nil, fmt.Errorf("invalid module file %s", file)
			}
			return dir, mod, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil, fmt.Errorf("no HF application found from %s", start)
		}
		dir = parent
	}
}

func discoveryRoot(start string) (string, error) {
	dir, mod, err := nearestModule(start)
	if err != nil {
		return "", err
	}
	file := filepath.Join(dir, "go.mod")
	hf := mod.Module.Mod.Path == bundle.Framework
	for _, dep := range mod.Require {
		if dep.Mod.Path == bundle.Framework {
			hf = true
			break
		}
	}
	if !hf {
		return "", fmt.Errorf("no HF application in module %s", file)
	}
	root := appRoot(dir)
	// A separate (or symlinked) src module is not part of this module.
	if root != dir {
		if info, err := os.Lstat(root); err != nil || !info.IsDir() {
			return "", fmt.Errorf("expected ordinary directory: %s", root)
		}
		if _, err := os.Lstat(filepath.Join(root, "go.mod")); !os.IsNotExist(err) {
			return "", fmt.Errorf("separate Go module at %s; specify the application directory", root)
		}
	}
	if info, err := os.Lstat(filepath.Join(root, "modules")); err != nil || !info.IsDir() {
		return "", fmt.Errorf("no HF application in module %s", file)
	}
	return root, nil
}

func discoverApplication(args []string, syntax string) (appHelp, error) {
	dir := "."
	if len(args) > 1 || len(args) == 1 && (args[0] == "" || strings.HasPrefix(args[0], "-")) {
		return appHelp{}, errors.New("usage: " + syntax)
	}
	if len(args) == 1 {
		dir = args[0]
	}
	root, err := discoveryRoot(dir)
	if err != nil {
		return appHelp{}, err
	}
	plan, err := checkDiscovery(root)
	if err != nil {
		return appHelp{}, fmt.Errorf("check assembly: %w\nCheck local dependencies. For missing or stale assembly, run hf generate %q.", err, root)
	}
	return applicationHelp(plan)
}

// The checker and the weaver both invoke Go. Scope the environment to this
// synchronous CLI query so neither follows a parent workspace or fetches code.
func checkDiscovery(root string) (*compiler.Plan, error) {
	var plan *compiler.Plan
	offline := [][2]string{{"GOPROXY", "off"}, {"GONOPROXY", "none"}, {"GOSUMDB", "off"}}
	err := withQueryGo(root, offline, func() error {
		var err error
		plan, err = compiler.Generate(root, true)
		return err
	})
	return plan, err
}

// Installation previews need access to the user's module proxy. They still
// isolate the workspace, build flags and toolchain like offline discovery.
func withQueryGo(root string, settings [][2]string, fn func() error) error {
	settings = append(settings, [2]string{"GOWORK", "off"}, [2]string{"GOTOOLCHAIN", "local"}, [2]string{"GO111MODULE", "on"})
	for _, setting := range settings {
		key, value := setting[0], setting[1]
		old, set := os.LookupEnv(key)
		if err := os.Setenv(key, value); err != nil {
			return err
		}
		defer func() {
			if set {
				os.Setenv(key, old)
			} else {
				os.Unsetenv(key)
			}
		}()
	}
	data, err := goOutput(root, "env", "-json", "GOFLAGS", "GOCACHEPROG")
	if err != nil {
		return err
	}
	var env struct{ GOFLAGS, GOCACHEPROG string }
	if err := json.Unmarshal(data, &env); err != nil {
		return err
	}
	if env.GOCACHEPROG != "" {
		return errors.New("read-only discovery requires the local Go cache; unset GOCACHEPROG")
	}
	flags, err := discoveryFlags(env.GOFLAGS)
	if err != nil {
		return err
	}
	if old, set := os.LookupEnv("GOFLAGS"); set {
		defer os.Setenv("GOFLAGS", old)
	} else {
		defer os.Unsetenv("GOFLAGS")
	}
	if err := os.Setenv("GOFLAGS", flags); err != nil {
		return err
	}
	return fn()
}

// Preserve build selection without inheriting output paths, compiler wrappers
// or profiling flags. Go's single-module default is readonly or vendor.
func discoveryFlags(flags string) (string, error) {
	safe := []string{"-buildvcs=false"}
	for field := range strings.FieldsSeq(flags) {
		key, value, _ := strings.Cut(strings.TrimLeft(field, "-"), "=")
		if strings.ContainsAny(field, "'\"") {
			return "", errors.New("use unquoted GOFLAGS for read-only discovery, e.g. -tags=one,two")
		}
		switch key {
		case "tags", "race", "asan", "msan", "trimpath", "p", "v", "a":
			safe = append(safe, field)
		case "mod":
			if value == "mod" {
				field = "-mod=readonly"
			}
			safe = append(safe, field)
		case "buildvcs": // Do not inspect VCS state.
		default:
			return "", fmt.Errorf("unsupported GOFLAGS -%s for read-only discovery", key)
		}
	}
	return strings.Join(safe, " "), nil
}

func listApplication(w io.Writer, args []string) error {
	asJSON := len(args) > 0 && args[0] == "--json"
	if asJSON {
		args = args[1:]
	}
	help, err := discoverApplication(args, appListUsage)
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(w).Encode(struct {
			Commands []compiler.CommandHelp `json:"commands"`
		}{help.Commands})
	}
	for _, c := range help.Commands {
		line := c.Usage
		if c.Summary != "" {
			line = fmt.Sprintf("%-24s  %s", line, c.Summary)
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}

func helpApplication(w io.Writer, name string, args []string) error {
	help, err := discoverApplication(args, appHelpUsage)
	if err != nil {
		return err
	}
	for _, c := range help.Commands {
		if c.Name != name {
			continue
		}
		var text strings.Builder
		if c.Summary != "" {
			fmt.Fprintln(&text, c.Summary)
			fmt.Fprintln(&text)
		}
		fmt.Fprintln(&text, "Usage: app", c.Usage)
		if c.Example != "" {
			fmt.Fprintln(&text, "Example: app", c.Example)
		}
		_, err = io.WriteString(w, text.String())
		return err
	}
	return fmt.Errorf("unknown application command %q\nRun hf list --app to list application commands.", name)
}
