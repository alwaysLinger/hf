package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"

	bundle "github.com/huangdijia/hyperf-go/src"
	"github.com/huangdijia/hyperf-go/src/config"
	"github.com/huangdijia/hyperf-go/src/internal/compiler"
)

// version is set by the distribution build. go install records the module
// version in build info. Unstamped development builds never claim a release.
var version string

func versionString() string {
	v := version
	if v == "" {
		if info, ok := debug.ReadBuildInfo(); ok {
			v = info.Main.Version
		}
	}
	if v == "" || v == "(devel)" {
		v = "devel"
	}
	return fmt.Sprintf("hf %s %s %s/%s", v, runtime.Version(), runtime.GOOS, runtime.GOARCH)
}

func appRoot(dir string) string {
	if _, err := os.Stat(filepath.Join(dir, "modules")); os.IsNotExist(err) {
		if info, e := os.Stat(filepath.Join(dir, "src", "modules")); e == nil && info.IsDir() {
			return filepath.Join(dir, "src")
		}
	}
	return dir
}

func goOutput(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func doctor(dir string) error {
	fmt.Println(versionString())
	info, err := goOutput(dir, "list", "-m", "-json", bundle.Framework)
	if err != nil {
		return err
	}
	var dep struct {
		Main    bool
		Version string
		Replace *struct{ Version string }
	}
	if err = json.Unmarshal(info, &dep); err != nil {
		return err
	}
	mode := dep.Version
	switch {
	case dep.Main:
		mode = "source"
	case dep.Replace != nil:
		mode = "replacement"
		if dep.Replace.Version != "" {
			mode += " " + dep.Replace.Version
		}
	}
	fmt.Println("framework", bundle.Framework, mode)
	if _, err = config.LoadRuntime(config.New(nil), os.LookupEnv); err != nil {
		return err
	}
	fmt.Println("runtime environment OK")
	plan, err := compiler.Generate(dir, true)
	if err != nil {
		return fmt.Errorf("assembly: %w", err)
	}
	fmt.Printf("assembly OK (%d declarations, %d constructors)\n", len(plan.Entries), len(plan.Construction))
	return nil
}

func newProject(args []string) error {
	pinned := ""
	if len(args) > 0 && args[0] == "--require" {
		if len(args) < 3 || args[1] == "" {
			return errors.New(usage)
		}
		pinned, args = args[1], args[2:]
	}
	if len(args) < 1 || len(args) > 2 || strings.HasPrefix(args[0], "-") || args[0] == "" {
		return errors.New(usage)
	}
	name := "example.org/orders"
	if len(args) == 2 {
		name = args[1]
	}
	// A new module is not a member of a parent's workspace. Scope this to
	// the single CLI invocation and never change go.work or go env -w.
	previous, had := os.LookupEnv("GOWORK")
	if err := os.Setenv("GOWORK", "off"); err != nil {
		return err
	}
	defer func() {
		if had {
			_ = os.Setenv("GOWORK", previous)
		} else {
			_ = os.Unsetenv("GOWORK")
		}
	}()
	target, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	if _, err = os.Lstat(target); !os.IsNotExist(err) {
		return fmt.Errorf("choose a new directory: %s", target)
	}
	// Generate outside the destination. A failed module download or compile
	// leaves neither a partial project nor a change to an existing directory.
	stage, err := os.MkdirTemp(filepath.Dir(target), ".hf-new-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	root := filepath.Join(stage, "app")
	if err = bundle.CreateVersion(root, name, pinned); err != nil {
		return err
	}
	if pinned != "" {
		if _, err = goOutput(root, "mod", "download", bundle.Framework); err != nil {
			return err
		}
	}
	plan, err := compiler.Generate(root, false)
	if err != nil {
		return err
	}
	if _, err = goOutput(root, "build", "-mod=readonly", "-buildvcs=false", "-o", filepath.Join(stage, "check"), "."); err != nil {
		return err
	}
	if _, err = os.Lstat(target); !os.IsNotExist(err) {
		return fmt.Errorf("destination changed: %s", target)
	}
	if err = os.Rename(root, target); err != nil {
		return err
	}
	fmt.Printf("%s: %d declarations, %d constructors\n", args[0], len(plan.Entries), len(plan.Construction))
	return nil
}

//go:embed module.go.tmpl
var moduleTemplate string

//go:embed api.go.tmpl
var apiTemplate string

//go:embed rpc.go.tmpl
var rpcTemplate string

//go:embed rpcserver.go.tmpl
var rpcServerTemplate string

//go:embed job.go.tmpl
var jobTemplate string

//go:embed consumer.go.tmpl
var consumerTemplate string

//go:embed command.go.tmpl
var commandTemplate string

//go:embed registry.go.tmpl
var registryTemplate string

var validName = regexp.MustCompile("^[a-z][a-z0-9_]{0,62}$")

func makeModule(args []string) error {
	if len(args) < 2 || len(args) > 3 {
		return errors.New(usage)
	}
	name := args[1]
	if !validName.MatchString(name) || token.Lookup(name).IsKeyword() || name == "main" || name == "internal" || name == "vendor" || name == "testdata" || name == "serve" {
		return fmt.Errorf("invalid module name %q", name)
	}
	dir := "."
	if len(args) == 3 {
		dir = args[2]
	}
	root := appRoot(dir)
	modules := filepath.Join(root, "modules")
	if fi, err := os.Lstat(modules); err != nil || !fi.IsDir() {
		return fmt.Errorf("expected a modules directory in %s", root)
	}
	var tmpl, note string
	kind, pkg := args[0], name
	switch kind {
	case "component":
		pkg, tmpl, note = "component_"+name, componentTemplate, "GET /components/"+name+"/{value}, component:"+name+" VALUE"
	case "module":
		tmpl, note = moduleTemplate, fmt.Sprintf("GET /%s, command %s", name, name)
	case "api":
		tmpl, note = apiTemplate, fmt.Sprintf("/%s/v1, set HF_API_READER and HF_API_WRITER to enable access", name)
	case "rpc":
		pkg, tmpl, note = kind+"_"+name, rpcTemplate, "/"+name+"/echo, rpc:"+name+" ENDPOINT TEXT"
	case "job":
		pkg, tmpl, note = kind+"_"+name, jobTemplate, "job:"+name+" ID TEXT"
	case "consumer":
		pkg, tmpl, note = kind+"_"+name, consumerTemplate, "consume:"+name+" MESSAGE"
	case "command":
		pkg, tmpl, note = kind+"_"+name, commandTemplate, name+" TEXT"
	default:
		return errors.New(usage)
	}
	entry, err := createModule(modules, pkg, strings.ReplaceAll(tmpl, "{{name}}", name))
	if err != nil {
		return err
	}

	_, err = compiler.Generate(root, false)
	// Let an existing application provider win, even under a user-defined
	// package name. Add a shared default only for the expected dependency.
	var missing *compiler.MissingBindingError
	if errors.As(err, &missing) {
		var shared, source string
		switch {
		case (kind == "job" || kind == "consumer") && missing.Type == "*"+bundle.Framework+"/src/queue.Registry":
			shared, source = "hfjobs", registryTemplate
		case kind == "rpc" && missing.Type == "*"+bundle.Framework+"/src/rpc.Server":
			shared, source = "hfrpc", rpcServerTemplate
		}
		if shared != "" {
			provider, createErr := createModule(modules, shared, source)
			if createErr != nil {
				return errors.Join(err, createErr, entry.rollback())
			}
			_, err = compiler.Generate(root, false)
			if err != nil {
				return errors.Join(err, provider.rollback(), entry.rollback())
			}
			fmt.Printf("created %s (shared %s)\n", provider.path, strings.TrimPrefix(missing.Type, "*"+bundle.Framework+"/src/"))
		}
	}
	if err != nil {
		return errors.Join(err, entry.rollback())
	}
	fmt.Printf("created %s (%s)\n", entry.path, note)
	return nil
}

type moduleFile struct {
	path    string
	content []byte
}

func createModule(modules, pkg, source string) (moduleFile, error) {
	data, err := format.Source([]byte(source))
	if err != nil {
		return moduleFile{}, err
	}
	dest := filepath.Join(modules, pkg)
	if err = os.Mkdir(dest, 0755); err != nil {
		return moduleFile{}, err
	}
	entry := moduleFile{filepath.Join(dest, "entry.go"), data}
	f, err := os.OpenFile(entry.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return moduleFile{}, errors.Join(err, os.Remove(dest))
	}
	n, err := f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		entry.content = data[:n]
		return moduleFile{}, errors.Join(err, entry.rollback())
	}
	return entry, nil
}

func (m moduleFile) rollback() error {
	if current, e := os.ReadFile(m.path); e == nil && bytes.Equal(current, m.content) {
		return errors.Join(os.Remove(m.path), os.Remove(filepath.Dir(m.path)))
	}
	return fmt.Errorf("check changed module %s", m.path)
}
