//go:build linux || darwin

package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hyperf/hf"
)

// Exercise the real CLI and Go installer with a disposable module proxy. The
// candidate only implements "version", including a deliberately wrong response.
func TestUpdateCLIFileProxy(t *testing.T) {
	const stable, bad = "v1.2.3", "v1.3.0-rc.1"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	bin, app := filepath.Join(root, "bin"), filepath.Join(root, "app")
	hfBin, previous := filepath.Join(bin, "hf"), filepath.Join(bin, ".hf.previous")
	must(os.Mkdir(bin, 0700))
	must(os.Mkdir(app, 0700))
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GONOPROXY", "none")
	build := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-buildvcs=false",
		"-ldflags=-X=main.version="+stable, "-o", hfBin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build hf: %v\n%s", err, out)
	}
	original := hfFileInfo(t, hfBin)
	cache, proxy := filepath.Join(root, "cache"), filepath.Join(root, "proxy")
	t.Setenv("GOMODCACHE", cache)
	t.Setenv("GOPROXY", (&url.URL{Scheme: "file", Path: proxy}).String())
	t.Setenv("GONOSUMDB", hf.Framework)
	t.Setenv("GOBIN", filepath.Join(root, "unused"))
	// The module cache contains read-only directories even on failed installs.
	t.Cleanup(func() {
		_ = filepath.Walk(cache, func(path string, info os.FileInfo, err error) error {
			if err == nil && info.IsDir() {
				return os.Chmod(path, 0700)
			}
			return err
		})
	})
	versions := filepath.Join(proxy, hf.Framework, "@v")
	must(os.MkdirAll(versions, 0700))
	must(os.WriteFile(filepath.Join(versions, "list"), []byte(stable+"\n"+bad+"\n"), 0600))
	mod := "module " + hf.Framework + "\n\ngo 1.26.0\n"
	for _, v := range []string{stable, bad} {
		prefix := filepath.Join(versions, v)
		info := fmt.Sprintf(`{"Version":%q,"Time":"2026-01-01T00:00:00Z"}`, v)
		must(os.WriteFile(prefix+".info", []byte(info), 0600))
		must(os.WriteFile(prefix+".mod", []byte(mod), 0600))
		f, err := os.Create(prefix + ".zip")
		must(err)
		z := zip.NewWriter(f)
		for name, content := range map[string]string{
			"go.mod": mod,
			"cmd/hf/main.go": `package main
import ("fmt"; "os"; "runtime")
func main() {
	if len(os.Args) != 2 || os.Args[1] != "version" { os.Exit(1) }
	fmt.Println("hf", "` + stable + `", runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH)
}`,
		} {
			w, err := z.Create(hf.Framework + "@" + v + "/" + name)
			must(err)
			_, err = w.Write([]byte(content))
			must(err)
		}
		must(z.Close())
		must(f.Close())
	}
	files := map[string]string{"go.mod": "module example.org/demo\n", "go.sum": "", "go.work": "invalid workspace\n"}
	for name, data := range files {
		must(os.WriteFile(filepath.Join(app, name), []byte(data), 0600))
	}
	t.Setenv("GOWORK", filepath.Join(app, "go.work"))
	run := func(ok bool, args ...string) (stdout, stderr string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), hfBin, args...)
		cmd.Dir = app
		var log strings.Builder
		cmd.Stderr = &log
		out, err := cmd.Output()
		if (err == nil) != ok {
			t.Fatalf("hf %v: %v\n%s\n%s", args, err, out, log.String())
		}
		return string(out), log.String()
	}
	var check struct {
		Current, Target, Path, Channel string
		Available                      bool `json:"update_available"`
	}
	out, log := run(true, "update", "--check", "--json")
	must(json.Unmarshal([]byte(out), &check))
	if log != "" || check.Current != stable || check.Target != stable || check.Path != hfBin || check.Channel != "stable" || check.Available {
		t.Fatalf("unexpected check result: %+v, stderr %q", check, log)
	}
	run(true, "update")
	if !os.SameFile(original, hfFileInfo(t, hfBin)) {
		t.Fatal("same version replaced without --force")
	}
	// A missing version must still fail with --force.
	run(false, "update", "--force", "--version", "v1.2.4")
	// An existing file at the backup location is never implicitly expendable.
	must(os.WriteFile(previous, []byte("unrelated"), 0700))
	run(false, "update", "--version", stable, "--force")
	if contents, err := os.ReadFile(previous); err != nil || string(contents) != "unrelated" {
		t.Fatal("overwrote unrelated backup")
	}
	must(os.Remove(previous))
	if _, got := run(false, "update", "--version", bad, "--force"); !strings.Contains(got, "hf version self-check failed") {
		t.Fatalf("expected candidate version rejection, got %s", got)
	}
	want, _ := run(true, "version")
	if !os.SameFile(original, hfFileInfo(t, hfBin)) || !strings.HasPrefix(want, "hf "+stable+" ") {
		t.Fatal("check or invalid candidate changed the original tool")
	}
	entries, err := os.ReadDir(bin)
	must(err)
	if len(entries) != 1 {
		t.Fatalf("check or invalid candidate left files behind: %v", entries)
	}
	for _, args := range [][]string{
		{"update", "--force"}, {"update", "-f"},
		{"update", "--version", stable, "--force"}, {"update", "--version", stable, "-f"},
	} {
		out, log := run(true, args...)
		if strings.ContainsAny(log, "\r\x1b") || strings.Contains(out, "/5]") {
			t.Fatalf("unexpected non-terminal progress: stdout %q, stderr %q", out, log)
		}
		lines := strings.Split(strings.TrimSuffix(log, "\n"), "\n")
		if len(lines) != 5 {
			t.Fatalf("expected five progress lines: %q", log)
		}
		for i, line := range lines {
			if !strings.HasPrefix(line, fmt.Sprintf("[%d/5]", i+1)) {
				t.Fatalf("unexpected progress line: %q", line)
			}
		}
		if os.SameFile(original, hfFileInfo(t, hfBin)) || !os.SameFile(original, hfFileInfo(t, previous)) {
			t.Fatal("forced update did not replace and back up the original executable")
		}
		if got, _ := run(true, "version"); got != want {
			t.Fatalf("forced update: %q, want %q", got, want)
		}
		// Swap roles so the full CLI, not the version-only fixture, runs next.
		saved := filepath.Join(bin, "saved")
		must(os.Rename(hfBin, saved))
		must(os.Rename(previous, hfBin))
		must(os.Rename(saved, previous))
	}
	backup := hfFileInfo(t, previous)
	t.Setenv("PATH", bin)
	t.Setenv("GOPROXY", "off")
	run(true, "update", "--rollback")
	if got, _ := run(true, "version"); got != want || !os.SameFile(backup, hfFileInfo(t, hfBin)) {
		t.Fatalf("offline rollback: %q, want %q", got, want)
	}
	for name, data := range files {
		got, err := os.ReadFile(filepath.Join(app, name))
		must(err)
		if string(got) != data {
			t.Fatalf("update modified %s", name)
		}
	}
}
