package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Keep application status separate from CLI failures. The application has
// already written its diagnostic, if any, directly to stderr.
type applicationExit int

func (s applicationExit) Error() string { return fmt.Sprintf("application exited with status %d", s) }

func runApplication(args []string) error {
	if len(args) == 0 || args[0] == "" {
		return errors.New("usage: hf run COMMAND [ARG...]")
	}
	root, err := discoveryRoot(".")
	if err != nil {
		return err
	}
	interrupts := make(chan os.Signal, 2)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupts)
	tmp, err := applicationTemp(root)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	app, err := compileApplication(root, tmp, interrupts)
	if err != nil {
		return err
	}
	cmd := exec.Command(app, args...)
	cmd.Dir = root
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return waitApplication(cmd, interrupts)
}

func applicationTemp(root string) (string, error) {
	base, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", err
	}
	base, err = filepath.EvalSymlinks(base)
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(root, base); err == nil && filepath.IsLocal(rel) {
		return "", errors.New("choose a temporary directory outside the application")
	}
	return os.MkdirTemp(base, "hf-app-*")
}

const compilerArg0 = "hf:temporary-compiler"

func appFilename() string {
	if runtime.GOOS == "windows" {
		return "app.exe"
	}
	return "app"
}

// Never opt into an ambient parent workspace. An explicit GOWORK belongs
// to the invoking user and must apply to both builds and dev reloads.
func applicationWork() string {
	work := cmp.Or(os.Getenv("GOWORK"), "off")
	// discoveryRoot uses the real directory. Relative use entries in
	// go.work must resolve under the same spelling (e.g. /var on macOS).
	if filepath.IsAbs(work) {
		if dir, err := filepath.EvalSymlinks(filepath.Dir(work)); err == nil {
			return filepath.Join(dir, filepath.Base(work))
		}
	}
	return work
}

// Use a separate process for the whole toolchain, including assembly checks
// and weaving. A cancellation can then stop nested Go commands too. Only
// the parent owns the temporary directory and starts the built executable.
func compileApplication(root, dir string, interrupts <-chan os.Signal, mode ...string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(self, root)
	cmd.Args[0] = compilerArg0
	cmd.Args = append(cmd.Args, mode...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GOWORK="+applicationWork(), "GOTOOLCHAIN=local", "GO111MODULE=on",
		"GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH, "GOTMPDIR="+dir, "TMPDIR="+dir, "TEMP="+dir, "TMP="+dir)
	cmd.Stderr = os.Stderr
	if err := waitApplication(cmd, interrupts); err != nil {
		return "", err
	}
	return filepath.Join(dir, appFilename()), nil
}

// The private compiler starts in an empty scratch directory. Never publish
// into the source tree, inherit a user -o, or replace an existing binary.
func compileHere(root string, mode []string) error {
	// The whole build group receives cancellation. Stay alive until
	// os/exec reaps the Go child, even on hosts with no init reaper.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupts)
	err := compileProject(root, mode)
	select {
	case sig := <-interrupts:
		return applicationExit(128 + int(sig.(syscall.Signal)))
	default:
		return err
	}
}

func compileProject(root string, mode []string) error {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	if !strings.HasPrefix(filepath.Base(dir), "hf-app-") || !filepath.IsAbs(root) {
		return errors.New("expected a private build directory and absolute source path")
	}
	out := filepath.Join(dir, appFilename())
	if err := checkBuildDestination(out); err != nil {
		return err
	}
	flags, err := goOutput(root, "env", "GOFLAGS")
	if err != nil {
		return err
	}
	safe, err := discoveryFlags(string(flags))
	if err != nil {
		return err
	}
	if err := os.Setenv("GOFLAGS", safe); err != nil {
		return err
	}
	if len(mode) != 0 {
		if mode[0] != "dev" {
			return errors.New("unknown temporary build mode")
		}
		return compileDev(root, out, mode[1:])
	}
	plan, inputs, err := checkedBuildPlan(root, false)
	if err != nil {
		return err
	}
	defer inputs.Close()
	return buildExecutable(root, out, plan, inputs)
}

func waitApplication(cmd *exec.Cmd, interrupts <-chan os.Signal) error {
	select {
	case sig := <-interrupts:
		return applicationExit(128 + int(sig.(syscall.Signal)))
	default:
	}
	prepareApplication(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case sig := <-interrupts:
		signalApplication(cmd, sig)
		grace := time.NewTimer(10 * time.Second)
		defer grace.Stop()
		select {
		case err = <-done:
		case <-grace.C:
			signalApplication(cmd, os.Kill)
			err = <-done
		case <-interrupts:
			signalApplication(cmd, os.Kill)
			err = <-done
		}
		// An interrupted group leader can exit before its workers.
		// Finish its private process group, never the terminal group.
		if cmd.SysProcAttr != nil {
			signalApplication(cmd, os.Kill)
		}
		if cmd.Args[0] == compilerArg0 {
			return applicationExit(128 + int(sig.(syscall.Signal)))
		}
	}
	if _, ok := err.(*exec.ExitError); ok {
		return applicationExit(applicationStatus(cmd.ProcessState))
	}
	return err
}
