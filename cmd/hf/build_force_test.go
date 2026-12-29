package main

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildForce(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const project = "sample app"
	root := filepath.Join(parent, project)
	invokeJSON(t, parent, "", "new", "--json", "--preset", "minimal", project)
	dist := filepath.Join(root, "dist")
	check := func(result map[string]any, version string) string {
		t.Helper()
		app := filepath.Join(dist, "app")
		data, err := os.ReadFile(app)
		if err != nil {
			t.Fatal(err)
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(data))
		sums, err := os.ReadFile(filepath.Join(dist, "SHA256SUMS"))
		if err != nil || string(sums) != digest+"  app\n" || result["sha256"] != digest || result["dir"] != dist {
			t.Fatalf("mismatched artifact %s, checksum %q and result %v (%v)", digest, sums, result, err)
		}
		if out, err := exec.CommandContext(t.Context(), app, "version").CombinedOutput(); err != nil || !strings.Contains(string(out), version) {
			t.Fatalf("expected app version %s, got %q (%v)", version, out, err)
		}
		return digest
	}

	t.Setenv("HF_APP_VERSION", "1.2.3")
	first := check(invokeJSON(t, root, "", "build", "-f", "--json"), "1.2.3")
	t.Setenv("HF_APP_VERSION", "1.2.4")
	before := discoverySnapshot(t, dist)
	invokeJSON(t, root, "destination_exists", "build", "--json")
	for _, args := range [][]string{{"-f", "--force"}, {"--force", "--force"}, {"-f", "-f"}, {"--force", ".", "."}, {"--force=true"}} {
		invokeJSON(t, root, "invalid_arguments", append([]string{"build", "--json"}, args...)...)
	}
	probe := filepath.Join(root, "probe.go")
	for _, tc := range []struct{ code, source string }{
		{"build_failed", "package main\nvar _ = missingBuildSymbol\n"},
		{"invalid_build_inputs", "package main\nimport _ \"embed\"\n//go:embed dist/app\nvar previous []byte\n"},
	} {
		if err := os.WriteFile(probe, []byte(tc.source), 0600); err != nil {
			t.Fatal(err)
		}
		invokeJSON(t, root, tc.code, "build", "-f", "--json")
		if !maps.Equal(before, discoverySnapshot(t, dist)) {
			t.Fatalf("%s changed the previous release", tc.code)
		}
	}
	if err := os.Remove(probe); err != nil {
		t.Fatal(err)
	}
	second := check(invokeJSON(t, parent, "", "build", "--json", "--force", project), "1.2.4")
	if first == second {
		t.Fatal("new build was not installed")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".hf-build") {
			t.Fatalf("leftover build file: %s", e.Name())
		}
	}
}

// The build destination must be checked before the tool loads any source.
// Include directories and links in the snapshot without following them.
func TestBuildForceUnsafeDestination(t *testing.T) {
	for _, name := range []string{
		"plain-file", "empty", "missing-app", "missing-sums", "extra-file", "extra-dir",
		"app-dir", "sums-dir", "changed-app", "trailing-data", "wrong-path", "link-dist", "link-app", "link-sums",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			dist := filepath.Join(root, "dist")
			app, sums := filepath.Join(dist, "app"), filepath.Join(dist, "SHA256SUMS")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			write := func(path, data string) {
				t.Helper()
				must(os.WriteFile(path, []byte(data), 0700))
			}
			const body = "old application"
			sum := fmt.Sprintf("%x  app\n", sha256.Sum256([]byte(body)))
			if name == "plain-file" {
				write(dist, "not a build")
			} else {
				must(os.Mkdir(dist, 0700))
				if name != "empty" && name != "missing-app" {
					write(app, body)
				}
				if name != "empty" && name != "missing-sums" {
					write(sums, sum)
				}
			}
			switch name {
			case "extra-file":
				write(filepath.Join(dist, ".env"), "private")
			case "extra-dir":
				must(os.Mkdir(filepath.Join(dist, "data"), 0700))
			case "app-dir", "sums-dir":
				path := app
				if name == "sums-dir" {
					path = sums
				}
				must(os.Remove(path))
				must(os.Mkdir(path, 0700))
			case "changed-app":
				write(app, "new application")
			case "trailing-data":
				write(sums, sum+sum)
			case "wrong-path":
				write(sums, strings.Replace(sum, "  app", "  other", 1))
			case "link-dist", "link-app", "link-sums":
				path := map[string]string{"link-dist": dist, "link-app": app, "link-sums": sums}[name]
				target := filepath.Join(root, "outside")
				must(os.Rename(path, target))
				if err := os.Symlink(target, path); err != nil {
					t.Skipf("symlink not available: %v", err)
				}
			}
			snapshot := func() map[string]string {
				state := map[string]string{}
				must(filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
					if err != nil {
						return err
					}
					switch {
					case entry.IsDir():
						state[path] = "dir"
					case entry.Type()&os.ModeSymlink != 0:
						target, err := os.Readlink(path)
						must(err)
						state[path] = "link:" + target
					default:
						b, err := os.ReadFile(path)
						must(err)
						state[path] = "file:" + string(b)
					}
					return nil
				}))
				return state
			}
			before := snapshot()
			invokeJSON(t, root, "destination_exists", "build", "--force", "--json")
			if !maps.Equal(before, snapshot()) {
				t.Fatal("changed an unsafe destination or its target")
			}
		})
	}
}
