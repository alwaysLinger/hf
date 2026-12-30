package main

import (
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	internalaop "github.com/hyperf/hf/internal/aop"
)

func runAOPInspect(args []string) error {
	if len(args) > 0 && args[0] == "check" {
		return runAOPCheck(os.Stdout, args[1:])
	}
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
		kind := fs.String("kind", "point", "before, guard, around or point")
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
		if arg == "--" || arg == "-args" || (command == "run" && !strings.HasPrefix(arg, "-")) {
			break
		}
		if !strings.HasPrefix(arg, "-") {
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
	flag, err := aopToolexecFlag(parsed.dir, parsed.modfile, parsed.selection...)
	if err != nil {
		return err
	}
	if annotate {
		if err := internalaop.Sync(parsed.dir, "./...", "sync", parsed.selection); err != nil {
			return err
		}
	}
	cmdArgs := make([]string, 0, 2+len(parsed.prefix)+len(parsed.rest))
	cmdArgs = append(cmdArgs, args[0])
	cmdArgs = append(cmdArgs, parsed.prefix...)
	cmdArgs = append(cmdArgs, flag)
	cmdArgs = append(cmdArgs, parsed.rest...)
	return forwardTool("go", cmdArgs)
}

func runAOPTool(args []string) error {
	if len(args) < 4 {
		return errors.New("invalid internal aop-tool invocation")
	}
	for i := 2; i < len(args)-1; i++ {
		if args[i] == "--" {
			return aopProxy(args[0], args[1], args[i+1], args[i+2:], args[2:i])
		}
	}
	return errors.New("invalid internal aop-tool invocation")
}

func aopToolexecFlag(dir, modfile string, flags ...string) (string, error) {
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
	module, root, err := resolveModuleRoot(dir, modfile)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, `-toolexec="%s" aop-tool %s "%s"`, exe, module, root)
	for _, option := range flags {
		if strings.ContainsAny(option, "\r\n\"") {
			return "", fmt.Errorf("invalid build option %q", option)
		}
		fmt.Fprintf(&b, ` "%s"`, option)
	}
	b.WriteString(" --")
	return b.String(), nil
}

// resolveModuleRoot finds the active Go module path and directory for dir
// (or the current working directory), working both with GOWORK=off and under
// a multi-module go.work workspace.
func resolveModuleRoot(dir, modfile string) (string, string, error) {
	target := dir
	if target == "" {
		var err error
		target, err = os.Getwd()
		if err != nil {
			return "", "", err
		}
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", "", err
	}
	if resolved, err := filepath.EvalSymlinks(absTarget); err == nil {
		absTarget = resolved
	}
	listArgs := []string{"list", "-m"}
	if modfile != "" {
		listArgs = append(listArgs, "-modfile="+modfile)
	}
	listArgs = append(listArgs, "-f", "{{.Path}}\t{{.Dir}}")
	cmd := exec.Command("go", listArgs...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", "", err
	}
	var bestMod, bestDir string
	for line := range strings.Lines(strings.TrimSpace(string(out))) {
		mod, modDir, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || mod == "" || modDir == "" || mod == "command-line-arguments" {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(modDir); err == nil {
			modDir = resolved
		}
		rel, err := filepath.Rel(modDir, absTarget)
		if err == nil && (rel == "." || filepath.IsLocal(rel)) && len(modDir) >= len(bestDir) {
			bestMod, bestDir = mod, modDir
		}
	}
	if bestMod == "" || bestDir == "" || strings.ContainsAny(bestMod+bestDir, "\r\n\"") {
		return "", "", errors.New("run inside a Go module")
	}
	return bestMod, bestDir, nil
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

func aopProxy(module, root, tool string, args, flags []string) error {
	if strings.TrimSuffix(filepath.Base(tool), ".exe") != "compile" {
		return forwardTool(tool, args)
	}
	if len(args) == 1 && args[0] == "-V=full" {
		return aopCompilerVersion(module, root, tool)
	}
	path, _, variant := strings.Cut(os.Getenv("TOOLEXEC_IMPORTPATH"), " [")
	base := path
	if variant {
		base = strings.TrimSuffix(path, "_test")
	}
	if base != "command-line-arguments" && base != module && path != module && !strings.HasPrefix(path, module+"/") {
		return internalaop.CompileDependency(args, func(updated []string) error { return forwardTool(tool, updated) })
	}
	return internalaop.Compile(path, root, args, func(updated []string) error { return forwardTool(tool, updated) }, flags...)
}

// Go keys cached actions by the compiler's -V=full result. Hash the proxy
// binary, self-prefixed go.mod directives, and nested module boundaries so
// unrelated go.mod edits keep the cache warm while ownership changes still
// invalidate accurately.
func aopCompilerVersion(module, root, tool string) error {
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
	if _, err := io.WriteString(h, "\x00scope\n"); err != nil {
		return err
	}
	if err := internalaop.HashModuleScope(h, module, root); err != nil {
		return err
	}
	cmd := exec.Command(tool, "-V=full")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	fmt.Printf("%s hf-aop=%x module=%s\n", strings.TrimSpace(string(out)), h.Sum(nil), module)
	return nil
}

// checkAOP statically validates compile-time AOP bindings under dir when the
// application uses aop or //hyperf:before / //hyperf:aspect directives.
func checkAOP(dir string) (bool, error) {
	scanDir, pattern := dir, "./..."
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); errors.Is(err, os.ErrNotExist) {
		if info, err := os.Stat(filepath.Join(dir, "modules")); err == nil && info.IsDir() {
			scanDir, pattern = filepath.Join(dir, "modules"), "./modules/..."
		}
	}
	used, err := internalaop.HasUsage(scanDir, false)
	if err != nil || !used {
		return used, err
	}
	return true, internalaop.Check(dir, nil, pattern)
}
