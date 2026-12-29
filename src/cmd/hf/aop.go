package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	internalaop "github.com/hyperf/hf/src/internal/aop"
)

func runAOPInspect(args []string) error {
	if len(args) > 0 && (args[0] == "sync" || args[0] == "clean") {
		mode := args[0]
		args = args[1:]
		if mode == "sync" && len(args) > 0 && args[0] == "--check" {
			mode = "check"
			args = args[1:]
		}
		if len(args) > 1 {
			return errors.New("usage: hf aop sync [--check] [PACKAGE] | hf aop clean [PACKAGE]")
		}
		pattern := "./..."
		if len(args) == 1 {
			pattern = args[0]
		}
		if _, err := goflagsHasToolexec(""); err != nil {
			return err
		}
		return internalaop.Sync("", pattern, mode, nil)
	}
	if len(args) > 0 && args[0] == "gen" {
		fs := flag.NewFlagSet("hf aop gen", flag.ContinueOnError)
		kind := fs.String("kind", "point", "before, after, guard, around or point")
		name := fs.String("name", "", "advice function name")
		dry := fs.Bool("dry-run", false, "preview without writing")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() < 1 || fs.NArg() > 2 {
			return errors.New(genUsage)
		}
		pattern := "."
		if fs.NArg() == 2 {
			pattern = fs.Arg(0)
		}
		out, err := internalaop.Generate(pattern, fs.Arg(fs.NArg()-1), *kind, *name, *dry)
		if err != nil {
			return err
		}
		_, err = os.Stdout.WriteString(out)
		return err
	}
	const inspectUsage = "usage: hf aop <explain|preview|usages> [PACKAGE] <target|advice>"
	if len(args) < 2 || len(args) > 3 {
		return errors.New(inspectUsage)
	}
	switch args[0] {
	case "explain", "usages", "preview":
	default:
		return errors.New(inspectUsage)
	}
	pattern := "./..."
	query := args[1]
	if len(args) == 3 {
		pattern, query = args[1], args[2]
		if pattern == "" || strings.HasPrefix(pattern, "-") {
			return errors.New(inspectUsage)
		}
	}
	if query == "" || strings.HasPrefix(query, "-") {
		return errors.New(inspectUsage)
	}
	out, err := internalaop.Inspect(args[0], pattern, query)
	if err != nil {
		return err
	}
	_, err = os.Stdout.WriteString(out)
	return err
}

type aopGoArgs struct {
	dir       string
	prefix    []string
	rest      []string
	selection []string
	modfile   string
	fileDir   string
}

func parseAOPGoArgs(command string, args []string) (aopGoArgs, error) {
	parsed := aopGoArgs{rest: args}
	if len(args) > 0 && strings.HasPrefix(args[0], "-") {
		key, val, hasVal := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(args[0], "-"), "-"), "=")
		if key == "C" {
			if hasVal {
				parsed.dir = val
				parsed.prefix = args[:1]
				parsed.rest = args[1:]
			} else if len(args) >= 2 {
				parsed.dir = args[1]
				parsed.prefix = args[:2]
				parsed.rest = args[2:]
			}
		}
	}
	for i := 0; i < len(parsed.rest); i++ {
		arg := parsed.rest[i]
		if arg == "-args" {
			break
		}
		// After --, run and build still accept a named .go file. Never
		// interpret the following program arguments as Go flags.
		end := arg == "--"
		if end {
			if command == "test" || i+1 == len(parsed.rest) {
				break
			}
			arg = parsed.rest[i+1]
		}
		if end || !strings.HasPrefix(arg, "-") {
			// With -trimpath cmd/go hashes named files by basename and contents.
			// Ownership can still differ between identical copies.
			if strings.HasSuffix(arg, ".go") {
				file := arg
				if !filepath.IsAbs(file) {
					file = filepath.Join(parsed.dir, file)
				}
				dir, err := filepath.Abs(filepath.Dir(file))
				if err != nil {
					return aopGoArgs{}, err
				}
				parsed.fileDir = dir
			}
			if end || command == "run" {
				break
			}
			continue
		}
		key, value, hasValue := strings.Cut(strings.TrimPrefix(arg, "-"), "=")
		key = strings.TrimPrefix(key, "-")
		switch key {
		case "overlay":
			return aopGoArgs{}, errors.New("hf go: -overlay is unsupported for AOP analysis")
		case "toolexec":
			return aopGoArgs{}, errors.New("conflicting -toolexec flag")
		case "tags", "mod", "modfile":
			if !hasValue && i+1 < len(parsed.rest) {
				i++
				value = parsed.rest[i]
			}
			parsed.selection = append(parsed.selection, "-"+key+"="+value)
			if key == "modfile" {
				parsed.modfile = value
			}
		case "race", "asan", "msan":
			parsed.selection = append(parsed.selection, arg)
		case "exec", "gcflags", "ldflags", "asmflags", "p", "o", "pgo", "buildmode", "compiler", "pkgdir",
			"gccgoflags", "covermode", "coverpkg", "vet", "C":
			if !hasValue {
				i++
			}
		}
	}
	return parsed, nil
}

func goflagsHasToolexec(dir string) (bool, error) {
	raw, err := goOutput(dir, "env", "GOFLAGS")
	if err != nil {
		return false, err
	}
	for _, flag := range strings.Fields(string(raw)) {
		trimmed := strings.TrimLeft(flag, "'\"-")
		if trimmed == "overlay" || strings.HasPrefix(trimmed, "overlay=") {
			return false, errors.New("hf go: GOFLAGS -overlay is unsupported for AOP analysis")
		}
		if trimmed == "toolexec" || strings.HasPrefix(trimmed, "toolexec=") {
			return true, nil
		}
	}
	return false, nil
}

func runAOPGo(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: hf go <build|run|test> [ARG...]")
	}
	switch args[0] {
	case "build", "run", "test":
	default:
		return errors.New("usage: hf go <build|run|test> [ARG...]")
	}
	annotate := len(args) > 1 && args[1] == "--aop-annotate"
	if annotate {
		args = append([]string{args[0]}, args[2:]...)
	}
	parsed, err := parseAOPGoArgs(args[0], args[1:])
	if err != nil {
		return err
	}
	if conflict, err := goflagsHasToolexec(parsed.dir); err != nil {
		return err
	} else if conflict {
		return errors.New("GOFLAGS already selects a tool proxy")
	}
	o, err := internalaop.NewOverlay(parsed.dir, parsed.selection)
	if err != nil {
		return err
	}
	defer o.Close()
	selection, err := o.Flags(parsed.selection)
	if err != nil {
		return err
	}
	flag, err := aopToolexecFlag(parsed.dir, parsed.modfile, parsed.fileDir, selection...)
	if err != nil {
		return err
	}
	if annotate {
		if err := internalaop.Sync(parsed.dir, "./...", "sync", selection); err != nil {
			return err
		}
	}
	cmdArgs := make([]string, 0, 2+len(parsed.prefix)+len(parsed.rest))
	cmdArgs = append(cmdArgs, args[0])
	cmdArgs = append(cmdArgs, parsed.prefix...)
	cmdArgs = append(cmdArgs, flag)
	cmdArgs = append(cmdArgs, selection[len(parsed.selection):]...)
	cmdArgs = append(cmdArgs, parsed.rest...)
	return forwardTool("go", cmdArgs)
}

type aopModule struct {
	Path, Dir string
}

func runAOPTool(args []string) error {
	var modules []aopModule
	for len(args) >= 2 && !strings.HasPrefix(args[0], "-") {
		modules = append(modules, aopModule{Path: args[0], Dir: args[1]})
		args = args[2:]
	}
	i := slices.Index(args, "--")
	if len(modules) == 0 || i < 0 || i+1 >= len(args) {
		return errors.New("invalid internal aop-tool invocation")
	}
	return aopProxy(modules, args[i+1], args[i+2:], args[:i])
}

func aopToolexecFlag(dir, modfile, fileDir string, flags ...string) (string, error) {
	if testing.Testing() {
		return "", errors.New("hf aop weaving requires running the compiled hf binary")
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(exe, "\r\n\"") {
		return "", fmt.Errorf("executable path contains invalid characters: %q", exe)
	}
	modules, err := aopModules(dir, modfile, flags)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, `-toolexec="%s" aop-tool`, exe)
	for _, m := range modules {
		fmt.Fprintf(&b, ` "%s" "%s"`, m.Path, m.Dir)
	}
	if fileDir != "" {
		flags = append([]string{"-filedir=" + fileDir}, flags...)
	}
	for _, option := range flags {
		if strings.ContainsAny(option, "\r\n\"") {
			return "", fmt.Errorf("invalid build option %q", option)
		}
		fmt.Fprintf(&b, ` "%s"`, option)
	}
	b.WriteString(" --")
	return b.String(), nil
}

// With no module argument, go list -m returns every main module selected
// by go.work, including when the command starts outside any of them.
func aopModules(dir, modfile string, flags []string) ([]aopModule, error) {
	args := []string{"list", "-m", "-json=Path,Dir"}
	if modfile != "" {
		args = append(args, "-modfile="+modfile)
	}
	for _, flag := range flags {
		if strings.HasPrefix(flag, "-overlay=") {
			args = append(args, flag)
		}
	}
	out, err := goOutput(dir, args...)
	if err != nil {
		return nil, err
	}
	var modules []aopModule
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var m aopModule
		if err := dec.Decode(&m); err != nil {
			return nil, err
		}
		if m.Path == "" || m.Dir == "" || m.Path == "command-line-arguments" {
			return nil, errors.New("run inside a Go module or workspace")
		}
		m.Dir, err = filepath.EvalSymlinks(m.Dir)
		if err != nil {
			return nil, err
		}
		if strings.ContainsAny(m.Path+m.Dir, "\r\n\"") {
			return nil, fmt.Errorf("invalid module path or directory: %q %q", m.Path, m.Dir)
		}
		modules = append(modules, m)
	}
	if len(modules) == 0 {
		return nil, errors.New("run inside a Go module or workspace")
	}
	slices.SortFunc(modules, func(a, b aopModule) int { return strings.Compare(a.Path, b.Path) })
	return modules, nil
}

func forwardTool(tool string, args []string) error {
	cmd := exec.Command(tool, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if e, ok := errors.AsType[*exec.ExitError](err); ok {
			return applicationExit(e.ExitCode())
		}
		return err
	}
	return nil
}

func aopProxy(modules []aopModule, tool string, args, flags []string) error {
	var fileDir string
	if len(flags) > 0 && strings.HasPrefix(flags[0], "-filedir=") {
		fileDir, flags = strings.TrimPrefix(flags[0], "-filedir="), flags[1:]
	}
	name := strings.TrimSuffix(filepath.Base(tool), ".exe")
	if name == "cover" {
		files, err := internalaop.OverlayFiles(flags)
		if err != nil {
			return err
		}
		for i, arg := range args {
			if file := files[arg]; file != "" {
				args[i] = file
			}
		}
	}
	if name != "compile" {
		return forwardTool(tool, args)
	}
	if len(args) == 1 && args[0] == "-V=full" {
		return aopCompilerVersion(modules, tool, fileDir)
	}
	path, _, variant := strings.Cut(os.Getenv("TOOLEXEC_IMPORTPATH"), " [")
	base := path
	if variant {
		base = strings.TrimSuffix(path, "_test")
	}
	var roots []string
	for _, m := range modules {
		if base == "command-line-arguments" || base == m.Path || path == m.Path || strings.HasPrefix(path, m.Path+"/") {
			roots = append(roots, m.Dir)
		}
	}
	return internalaop.CompilePackage(path, roots, args, func(updated []string) error { return forwardTool(tool, updated) }, flags...)
}

// Go keys cached actions by the compiler's -V=full result. Hash the proxy
// binary, self-prefixed go.mod directives, and nested module boundaries so
// unrelated go.mod edits keep the cache warm while ownership changes still
// invalidate accurately.
func aopCompilerVersion(modules []aopModule, tool, fileDir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	f, err := os.Open(exe)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	fmt.Fprintf(h, "\x00scope %q\n", fileDir)
	for _, m := range modules {
		// File arguments can keep the same path while go.work switches
		// to a different checkout of the same module.
		fmt.Fprintf(h, "module:%q\n", m.Path)
		if fileDir != "" {
			fmt.Fprintf(h, "dir:%q\n", m.Dir)
		}
		if err := internalaop.HashModuleScope(h, m.Path, m.Dir); err != nil {
			return err
		}
	}
	cmd := exec.Command(tool, "-V=full")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	fmt.Printf("%s hf-aop=%x\n", strings.TrimSpace(string(out)), h.Sum(nil))
	return nil
}

// checkAOP statically validates compile-time AOP bindings under dir when the
// application uses src/aop or //hyperf:before / //hyperf:aspect directives.
func checkAOP(dir string) (bool, error) {
	scanDir, pattern := dir, "./..."
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); errors.Is(err, os.ErrNotExist) {
		if info, err := os.Stat(filepath.Join(dir, "modules")); err == nil && info.IsDir() {
			scanDir, pattern = filepath.Join(dir, "modules"), "./modules/..."
		}
	}

	used, err := internalaop.HasUsage(scanDir, false)
	if err != nil {
		return false, err
	}
	if !used {
		used, err = internalaop.NeedsCheck(dir)
		if err != nil || !used {
			return false, err
		}
	}
	return true, internalaop.Check(dir, nil, pattern)
}
