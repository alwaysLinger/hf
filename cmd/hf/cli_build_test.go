package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

type cliBuildKey struct {
	tool, dir, pkg, flags, env string
}

var (
	cliBuildMu sync.Mutex
	cliImages  = make(map[cliBuildKey][]byte)
)

// Cache only the bytes for this test process. Every caller gets its own
// executable, so an update, rollback or chmod cannot affect another test.
func buildTestCLI(t *testing.T, dir, dst, pkg string, flags ...string) {
	t.Helper()
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "build")
	cmd.Dir = dir
	cmd.Env = cmd.Environ()
	slices.Sort(cmd.Env)
	key := cliBuildKey{cmd.Path, dir, pkg, strings.Join(flags, "\x00"), strings.Join(cmd.Env, "\x00")}

	cliBuildMu.Lock()
	defer cliBuildMu.Unlock()
	image := cliImages[key]
	if image == nil {
		file := filepath.Join(t.TempDir(), "hf.exe")
		cmd.Args = append(cmd.Args, flags...)
		cmd.Args = append(cmd.Args, "-o", file, pkg)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build hf: %v\n%s", err, out)
		}
		image, err = os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		cliImages[key] = image
	}
	if err := os.WriteFile(dst, image, 0700); err != nil {
		t.Fatal(err)
	}
}
