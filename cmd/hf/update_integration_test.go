//go:build linux || darwin

package main

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hyperf/hf"
)

func buildUpdateCLI(t *testing.T, root, version string) string {
	t.Helper()
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	hfBin := filepath.Join(bin, "hf")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GONOPROXY", "none")
	build := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-buildvcs=false",
		"-ldflags=-X=main.version="+version, "-o", hfBin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build hf: %v\n%s", err, out)
	}
	cache := filepath.Join(root, "cache")
	t.Setenv("GOMODCACHE", cache)
	// The module cache contains read-only directories even on failed installs.
	t.Cleanup(func() {
		_ = filepath.Walk(cache, func(path string, info os.FileInfo, err error) error {
			if err == nil && info.IsDir() {
				return os.Chmod(path, 0700)
			}
			return err
		})
	})
	return hfBin
}

func writeUpdateModule(t *testing.T, proxy, path, version, file, source string) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	versions := filepath.Join(proxy, path, "@v")
	must(os.MkdirAll(versions, 0700))
	mod := "module " + path + "\n\ngo 1.26.0\n"
	info := fmt.Sprintf(`{"Version":%q,"Time":"2026-01-01T00:00:00Z"}`, version)
	writeTestFile(t, versions, version+".info", info)
	writeTestFile(t, versions, version+".mod", mod)
	f, err := os.Create(filepath.Join(versions, version+".zip"))
	must(err)
	z := zip.NewWriter(f)
	for name, content := range map[string]string{"go.mod": mod, file: source} {
		w, err := z.Create(path + "@" + version + "/" + name)
		must(err)
		_, err = w.Write([]byte(content))
		must(err)
	}
	must(z.Close())
	must(f.Close())
}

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
	hfBin := buildUpdateCLI(t, root, stable)
	previous := filepath.Join(bin, ".hf.previous")
	must(os.Mkdir(app, 0700))
	original := hfFileInfo(t, hfBin)
	proxy := filepath.Join(root, "proxy")
	t.Setenv("GOPROXY", (&url.URL{Scheme: "file", Path: proxy}).String())
	t.Setenv("GONOSUMDB", hf.Framework)
	t.Setenv("GOBIN", filepath.Join(root, "unused"))
	for _, v := range []string{stable, bad} {
		writeUpdateModule(t, proxy, hf.Framework, v, "cmd/hf/main.go", `package main
import ("fmt"; "os"; "runtime")
func main() {
	if len(os.Args) != 2 || os.Args[1] != "version" { os.Exit(1) }
	fmt.Println("hf", "`+stable+`", runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH)
}`)
	}
	writeTestFile(t, filepath.Join(proxy, hf.Framework, "@v"), "list", stable+"\n"+bad+"\n")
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
	t.Run("recovery", func(t *testing.T) {
		testUpdateRecovery(t, app, hfBin, previous, want)
	})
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

// Any attempt to run one of these backups, including a version probe
// during rollback, leaves a marker outside the installation.
func TestUpdateCLILegacyBackup(t *testing.T) {
	const old, next = "v1.2.3", "v1.2.4"
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hfBin := buildUpdateCLI(t, root, old)
	original := hfFileInfo(t, hfBin)
	backup := filepath.Join(filepath.Dir(hfBin), ".hf.previous")
	marker := filepath.Join(root, "ran-legacy")
	t.Setenv("HF_TEST_LEGACY_MARKER", marker)
	if err := os.MkdirAll(filepath.Join(root, "src/cmd/hf"), 0700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, "src/cmd/hf/main.go", `package main
import "os"
func main() { os.WriteFile(os.Getenv("HF_TEST_LEGACY_MARKER"), []byte("ran"), 0600) }
`)
	proxy := filepath.Join(root, "proxy")
	t.Setenv("GOPROXY", (&url.URL{Scheme: "file", Path: proxy}).String())
	t.Setenv("GONOSUMDB", hf.Framework)
	writeUpdateModule(t, proxy, hf.Framework, next, "cmd/hf/main.go", `package main
import ("fmt"; "runtime")
func main() { fmt.Println("hf", "`+next+`", runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH) }
`)
	writeTestFile(t, filepath.Join(proxy, hf.Framework, "@v"), "list", next+"\n")
	buildBackup := func(t *testing.T, module string) {
		t.Helper()
		writeTestFile(t, root, "go.mod", "module "+module+"\n\ngo 1.26.0\n")
		runCmd(t, root, "go", "build", "-buildvcs=false", "-o", backup, "./src/cmd/hf")
	}
	reject := func(t *testing.T, reason string) {
		t.Helper()
		before := discoverySnapshot(t, filepath.Dir(hfBin))
		prior := hfFileInfo(t, backup)
		if out := runCmd(t, root, hfBin, "update", "--check", "--version", next); !strings.Contains(out, "update available") {
			t.Fatal(out)
		}
		for _, args := range [][]string{{"--version", next}, {"--force", "--version", next}, {"--rollback"}} {
			cmd := exec.CommandContext(t.Context(), hfBin, append([]string{"update"}, args...)...)
			cmd.Dir = root
			out, err := cmd.CombinedOutput()
			msg := string(out)
			legacy := reason == legacyHFPackage
			if err == nil || !strings.Contains(msg, reason) || !strings.Contains(msg, backup) ||
				strings.Contains(msg, "go install") || strings.Contains(msg, "[2/5]") ||
				strings.Contains(msg, "go version -m") != legacy || strings.Contains(msg, "move it") != legacy {
				t.Errorf("update %v: %v\n%s", args, err, out)
			}
			if _, err := os.Lstat(marker); !os.IsNotExist(err) {
				t.Fatal("executed a rejected backup")
			}
			if !os.SameFile(original, hfFileInfo(t, hfBin)) || !os.SameFile(prior, hfFileInfo(t, backup)) ||
				!maps.Equal(before, discoverySnapshot(t, filepath.Dir(hfBin))) {
				t.Fatal("changed the installation before migration")
			}
		}
	}
	for _, name := range []string{"old module", "unknown executable", "unsafe permissions"} {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(func() { os.Remove(backup) })
			reason := "unrecognized hf backup"
			switch name {
			case "old module":
				buildBackup(t, "github.com/hyperf/hyperf-go")
			case "unknown executable":
				if err := os.WriteFile(backup, []byte("#!/bin/sh\necho ran > \"$HF_TEST_LEGACY_MARKER\"\n"), 0700); err != nil {
					t.Fatal(err)
				}
			case "unsafe permissions":
				buildBackup(t, hf.Framework)
				if err := os.Chmod(backup, 0777); err != nil {
					t.Fatal(err)
				}
				reason = "unsafe"
			}
			reject(t, reason)
		})
	}
	buildBackup(t, hf.Framework)
	legacy := hfFileInfo(t, backup)
	reject(t, legacyHFPackage)
	// A legacy backup arriving after preflight must still survive the swap.
	candidate := filepath.Join(root, "candidate")
	if err := os.WriteFile(candidate, []byte("candidate"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := replaceHF(t.Context(), hfBin, candidate, original, func(string) error {
		t.Fatal("replaced a legacy backup")
		return nil
	}); !errors.Is(err, errLegacyHFBackup) {
		t.Fatalf("late backup: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("executed legacy backup")
	}
	archive := filepath.Join(root, "saved-legacy")
	if err := os.Rename(backup, archive); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(archive, backup); err != nil {
		t.Fatal(err)
	}
	if err := checkHFPath(hfBin); err == nil || !strings.Contains(err.Error(), "unsafe") {
		t.Fatalf("followed a backup symlink: %v", err)
	}
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	runCmd(t, root, hfBin, "update", "--version", next)
	installed := hfFileInfo(t, hfBin)
	if os.SameFile(original, installed) || !os.SameFile(original, hfFileInfo(t, backup)) {
		t.Fatal("update did not save the original CLI")
	}
	// The proxy's tiny candidate only implements version. Use the real
	// offline replacement and verification paths to restore the original.
	err = replaceHF(t.Context(), hfBin, "", installed, func(file string) error {
		_, err := (updateProgress{}).verifyHF(t.Context(), file, "")
		return err
	})
	if err != nil || !os.SameFile(original, hfFileInfo(t, hfBin)) ||
		!os.SameFile(installed, hfFileInfo(t, backup)) || !os.SameFile(legacy, hfFileInfo(t, archive)) {
		t.Fatalf("rollback or legacy archive changed unexpectedly: %v", err)
	}
}

// A successful response for @main can be stale. Only the local Git repository
// has the new version, and only the proxy has the module needed to build it.
func TestUpdateCLIDirect(t *testing.T) {
	const old, latest, dep = "v1.2.3", "v1.2.4", "github.com/example/fixture"
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hfBin := buildUpdateCLI(t, root, old)
	original := hfFileInfo(t, hfBin)
	backup := filepath.Join(root, "bin", ".hf.previous")

	proxy := filepath.Join(root, "proxy")
	writeUpdateModule(t, proxy, hf.Framework, old, "cmd/hf/main.go", "package main")
	writeUpdateModule(t, proxy, dep, old, "fixture.go", `package fixture
const Source="proxy"`)
	writeTestFile(t, filepath.Join(proxy, hf.Framework, "@v"), "main.info", fmt.Sprintf(`{"Version":%q,"Time":"2026-01-01T00:00:00Z"}`, old))
	var mainHits atomic.Int32
	var fetchedDependency atomic.Bool
	files := http.FileServer(http.Dir(proxy))
	const token = "fixture-proxy-token"
	server := httptest.NewServer(http.StripPrefix("/"+token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + hf.Framework + "/@v/main.info":
			mainHits.Add(1)
		case "/" + dep + "/@v/" + old + ".zip":
			fetchedDependency.Store(true)
		}
		files.ServeHTTP(w, r)
	})))
	defer server.Close()

	// Keep the fixture independent of the developer's Git config, credentials,
	// and Go settings. Direct VCS lookups can use only this file:// repository.
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "cmd", "hf"), 0700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, repo, "go.mod", "module "+hf.Framework+"\n\ngo 1.26.0\n\nrequire "+dep+" "+old+"\n")
	writeTestFile(t, repo, "cmd/hf/main.go", `package main
import ("fmt"; "runtime"; "github.com/example/fixture")
func main() {
	if fixture.Source == "proxy" { fmt.Println("hf", "`+latest+`", runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH) }
}`)
	repoURL := (&url.URL{Scheme: "file", Path: repo}).String()
	writeTestFile(t, root, ".gitconfig", fmt.Sprintf("[url %q]\n    insteadOf = https://%s\n", repoURL, hf.Framework))
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "TMPDIR=" + root,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL=file", "GIT_TERMINAL_PROMPT=0"}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir, cmd.Env = repo, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", args[0], err, out)
		}
	}
	git("init", "-b", "main")
	git("add", "go.mod", "cmd/hf/main.go")
	git("-c", "user.email=fixture@example.org", "-c", "user.name=fixture", "commit", "-m", "new main")
	git("tag", latest)

	trace := filepath.Join(root, "git.log")
	env = append(env, "GIT_TRACE="+trace, "GOENV=off", "GOTOOLCHAIN=local", "GOSUMDB=off",
		"GOCACHE="+strings.TrimSpace(runCmd(t, root, "go", "env", "GOCACHE")),
		"GOMODCACHE="+os.Getenv("GOMODCACHE"), "GOPROXY="+server.URL+"/"+token+",off")
	vcs := hf.Framework + ":git,*:off"
	run := func(ok bool, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), hfBin, append([]string{"update", "--channel", "main"}, args...)...)
		cmd.Dir, cmd.Env = root, append(env, "GOVCS="+vcs)
		out, err := cmd.CombinedOutput()
		if strings.Contains(string(out), server.URL) || strings.Contains(string(out), token) {
			t.Fatal("hf update exposed proxy settings")
		}
		if (err == nil) != ok {
			t.Fatalf("update %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	out := run(true, "--check")
	if mainHits.Load() != 1 || !strings.Contains(out, "already up to date") || !strings.Contains(out, "hf update --check --channel main --direct") {
		t.Fatalf("missing cached main result or hint: %s", out)
	}
	if _, err := os.Stat(trace); !os.IsNotExist(err) {
		t.Fatal("default check invoked Git")
	}
	vcs = "*:off"
	if out := run(false, "--direct", "--check"); !strings.Contains(out, "direct") || strings.Contains(out, "GOVCS") {
		t.Fatalf("direct failure: %s", out)
	}
	vcs = hf.Framework + ":git,*:off"
	var report updateReport
	out = run(true, "--direct", "--check", "--json")
	if json.Unmarshal([]byte(out), &report) != nil || report.Current != old || report.Target != latest || report.Channel != "main" || !report.Available {
		t.Fatalf("direct check: %s", out)
	}
	if _, err := os.Stat(backup); !os.IsNotExist(err) || !os.SameFile(original, hfFileInfo(t, hfBin)) {
		t.Fatal("check changed the installation")
	}
	run(true, "--direct")
	if mainHits.Load() != 1 || !fetchedDependency.Load() || !os.SameFile(original, hfFileInfo(t, backup)) || os.SameFile(original, hfFileInfo(t, hfBin)) {
		t.Fatal("expected direct update with a proxied dependency and backup")
	}
}
