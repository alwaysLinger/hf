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

	bundle "github.com/hyperf/hf/src"
)

// Exercise the real CLI and Go installer with a disposable module proxy. The
// candidate only implements "version", including a deliberately wrong response.
func TestUpdateCLIFileProxy(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	bin, app := filepath.Join(root, "bin"), filepath.Join(root, "app")
	hf, previous := filepath.Join(bin, "hf"), filepath.Join(bin, ".hf.previous")
	must(os.Mkdir(bin, 0700))
	must(os.Mkdir(app, 0700))
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GONOPROXY", "none")
	build := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-buildvcs=false", "-o", hf, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build hf: %v\n%s", err, out)
	}
	original, err := os.Stat(hf)
	must(err)
	cache, proxy := filepath.Join(root, "cache"), filepath.Join(root, "proxy")
	t.Setenv("GOMODCACHE", cache)
	t.Setenv("GOPROXY", (&url.URL{Scheme: "file", Path: proxy}).String())
	t.Setenv("GONOSUMDB", bundle.Framework)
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
	versions := filepath.Join(proxy, bundle.Framework, "@v")
	must(os.MkdirAll(versions, 0700))
	const stable, bad = "v1.2.3", "v1.3.0-rc.1"
	must(os.WriteFile(filepath.Join(versions, "list"), []byte(stable+"\n"+bad+"\n"), 0600))
	mod := "module " + bundle.Framework + "\n\ngo 1.26.0\n"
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
			"src/cmd/hf/main.go": `package main
import ("fmt"; "os"; "runtime")
func main() {
	if len(os.Args) != 2 || os.Args[1] != "version" { os.Exit(1) }
	fmt.Println("hf", "` + stable + `", runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH)
}`,
		} {
			w, err := z.Create(bundle.Framework + "@" + v + "/" + name)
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
	run := func(ok bool, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), hf, args...)
		cmd.Dir = app
		out, err := cmd.CombinedOutput()
		if (err == nil) != ok {
			t.Fatalf("hf %v: %v\n%s", args, err, out)
		}
		return out
	}
	var check struct {
		Current, Target, Path, Channel string
		Available                      bool `json:"update_available"`
	}
	must(json.Unmarshal(run(true, "update", "--check", "--json", "--channel", "stable"), &check))
	if check.Current != "devel" || check.Target != stable || check.Path != hf || check.Channel != "stable" || !check.Available {
		t.Fatalf("unexpected check result: %+v", check)
	}
	// An existing file at the backup location is never implicitly expendable.
	must(os.WriteFile(previous, []byte("unrelated"), 0700))
	run(false, "update", "--version", stable)
	if contents, err := os.ReadFile(previous); err != nil || string(contents) != "unrelated" {
		t.Fatal("overwrote unrelated backup")
	}
	must(os.Remove(previous))
	if got := run(false, "update", "--version", bad); !strings.Contains(string(got), "hf version self-check failed") {
		t.Fatalf("expected candidate version rejection, got %s", got)
	}
	after, err := os.Stat(hf)
	must(err)
	if !os.SameFile(original, after) || !strings.HasPrefix(string(run(true, "version")), "hf devel ") {
		t.Fatal("check or invalid candidate changed the original tool")
	}
	entries, err := os.ReadDir(bin)
	must(err)
	if len(entries) != 1 {
		t.Fatalf("check or invalid candidate left files behind: %v", entries)
	}
	run(true, "update", "--version", stable)
	want := string(run(true, "version"))
	if !strings.HasPrefix(want, "hf "+stable+" ") {
		t.Fatal(want)
	}
	// Swap roles so the full CLI, not the version-only fixture, runs rollback.
	saved := filepath.Join(bin, "saved")
	must(os.Rename(hf, saved))
	must(os.Rename(previous, hf))
	must(os.Rename(saved, previous))
	t.Setenv("PATH", bin)
	t.Setenv("GOPROXY", "off")
	run(true, "update", "--rollback")
	if got := string(run(true, "version")); got != want {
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
