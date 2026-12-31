package aopcompiler

import (
	"bytes"
	"go/version"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/module"
	"golang.org/x/mod/zip"
)

func writeOverlayFile(t *testing.T, path, src string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestBindingRootSymlinks(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	for _, path := range []string{".hf", ".hf/aop", ".hf/aop/example.org", ".hf/aop/example.org/app/bind.go"} {
		t.Run(path, func(t *testing.T) {
			dir := t.TempDir()
			testModule(t, dir)
			link := filepath.Join(dir, path)
			if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
				t.Fatal(err)
			}
			for _, dest := range []string{t.TempDir(), filepath.Join(dir, "missing")} {
				if err := os.Symlink(dest, link); err != nil {
					t.Fatal(err)
				}
				_, overlayErr := NewOverlay(dir, nil)
				_, preparedErr := NewOverlay(dir, []string{"-overlay=ready.json"})
				for _, err := range []error{overlayErr, preparedErr, ValidateBindingRoot(dir), HashBindings(new(bytes.Buffer), dir), HashSelectedBindings(new(bytes.Buffer), dir, []string{"example.org/app"})} {
					if err == nil || !strings.Contains(filepath.ToSlash(err.Error()), path) || !strings.Contains(err.Error(), "symlink") {
						t.Fatalf("expected a diagnostic at %s, got %v", link, err)
					}
				}
				if err := os.Remove(link); err != nil {
					t.Fatal(err)
				}
			}
			if err := ValidateBindingRoot(dir); err != nil {
				t.Fatalf("empty binding directory: %v", err)
			}
		})
	}
}

func TestBindingDigest(t *testing.T) {
	dir := t.TempDir()
	digest := func() string {
		t.Helper()
		var buf bytes.Buffer
		if err := HashBindings(&buf, dir); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	name := filepath.Join(dir, ".hf/aop/example.org/app/bind.go")
	before := digest()
	writeOverlayFile(t, name, "package app")
	first := digest()
	writeOverlayFile(t, name, "package app\n")
	if first == before || digest() == first {
		t.Fatal("binding changes did not affect cache key")
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if digest() != before {
		t.Fatal("empty binding directory changed cache key")
	}

	// HashSelectedBindings ignores unselected bindings and tracks only active targets.
	active := filepath.Join(dir, ".hf/aop/example.org/active/bind.go")
	inactive := filepath.Join(dir, ".hf/aop/example.org/inactive/bind.go")
	writeOverlayFile(t, active, "package active\n")
	writeOverlayFile(t, inactive, "//go:build inactive\n\npackage inactive\n")
	selected := func(targets ...string) string {
		t.Helper()
		var buf bytes.Buffer
		if err := HashSelectedBindings(&buf, dir, targets); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	s1 := selected("example.org/active", "command-line-arguments")
	writeOverlayFile(t, inactive, "//go:build inactive\n\npackage inactive\n// changed\n")
	if s2 := selected("example.org/active", "command-line-arguments"); s2 != s1 {
		t.Fatalf("inactive rule changed selected digest: %q != %q", s2, s1)
	}
	writeOverlayFile(t, active, "package active\n// changed\n")
	if s3 := selected("example.org/active"); s3 == s1 {
		t.Fatal("active rule edit did not change selected digest")
	}
}

func TestOverlayToolchainContext(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-tags=enabled")
	t.Setenv("GOOS", "linux")
	t.Setenv("GOARCH", "amd64")
	t.Setenv("GOAMD64", "v3")
	t.Setenv("CGO_ENABLED", "0")
	dir := t.TempDir()
	testModule(t, dir)
	writeOverlayFile(t, filepath.Join(dir, "target.go"), "package sample")
	cmd := exec.CommandContext(t.Context(), "go", "env", "GOVERSION")
	cmd.Dir = dir
	active, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	// This test binary may have been built by a different Go release.
	const common = "//go:build linux && amd64.v3 && !cgo && enabled && "
	v := strings.TrimSpace(string(active))
	modern := version.Compare(v, "go1.27") >= 0
	for tag, want := range map[string]bool{"go1.27": modern, "!go1.27": !modern} {
		writeOverlayFile(t, filepath.Join(dir, ".hf/aop/sample/bind.go"), common+tag+"\n\npackage sample")
		o, err := NewOverlay(dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		o.Close()
		if (len(o.Targets()) == 1) != want {
			t.Fatalf("go version %s: %s selected %v", v, tag, o.Targets())
		}
	}
}

func TestOverlayRaceOverrides(t *testing.T) {
	t.Setenv("GOWORK", "off")
	dir := t.TempDir()
	testModule(t, dir)
	writeOverlayFile(t, filepath.Join(dir, "target.go"), "package sample")
	writeOverlayFile(t, filepath.Join(dir, ".hf/aop/sample/bind.go"), "//go:build !race\n\npackage sample")
	for _, tc := range []struct {
		defaults, flags string
		active          bool
	}{
		{"-race", "-race=false", true},
		{"", "-race -race=false", true},
		{"-race", "--race=0", true},
		{"", "-race=FALSE", true},
		{"-race=false", "-race", false},
		{"", "-race=0 -race=1", false},
	} {
		t.Setenv("GOFLAGS", tc.defaults)
		o, err := NewOverlay(dir, strings.Fields(tc.flags))
		if err != nil {
			t.Fatal(err)
		}
		o.Close()
		if (len(o.Targets()) > 0) != tc.active {
			t.Errorf("GOFLAGS=%q %s: targets %v, want active=%t", tc.defaults, tc.flags, o.Targets(), tc.active)
		}
	}
}

func TestOverlayTargets(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	dir := t.TempDir()
	testModule(t, dir)
	writeOverlayFile(t, filepath.Join(dir, "target.go"), "package sample")
	writeOverlayFile(t, filepath.Join(dir, ".hf/aop/sample/bind.go"), "//go:build enabled\n\npackage sample")
	o, err := NewOverlay(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	o.Close()
	if len(o.Replace) != 0 {
		t.Fatalf("inactive binding: %v", o.Replace)
	}
	flags := []string{"-tags", "enabled"}
	o, err = NewOverlay(dir, flags)
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	if !slices.Equal(o.Targets(), []string{"sample"}) || len(o.Replace) != 2 {
		t.Fatalf("overlay %v, targets %v", o.Replace, o.Targets())
	}
	t.Run("GOFLAGS overlay conflict", func(t *testing.T) {
		file := filepath.Join(dir, "overlay.json")
		writeOverlayFile(t, file, "{}")
		t.Setenv("GOFLAGS", "-overlay="+file+" -tags=enabled")
		if _, err := NewOverlay(dir, nil); err == nil || !strings.Contains(err.Error(), "-overlay") {
			t.Fatalf("GOFLAGS overlay conflict: %v", err)
		}
	})
	for _, name := range []string{virtualBinding, virtualRuntime} {
		file := filepath.Join(dir, name)
		writeOverlayFile(t, file, "package sample")
		if _, err := NewOverlay(dir, flags); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("missing overlay collision: %v", err)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"fmt", RuntimePath, RuntimePath + "/runtime", RuntimePath + "/aoptest"} {
		file := filepath.Join(dir, ".hf/aop", path, "bind.go")
		writeOverlayFile(t, file, "package fake")
		if _, err := NewOverlay(dir, nil); err == nil || !strings.Contains(err.Error(), "unsupported") {
			t.Fatalf("unsupported %s: %v", path, err)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
}

func TestVersionedOverlay(t *testing.T) {
	if testing.Short() {
		t.Skip("local module proxy")
	}
	t.Run("module", func(t *testing.T) { testVersionedOverlay(t, "example.org/lib", false) })
	t.Run("legacy", func(t *testing.T) { testVersionedOverlay(t, "example.org/lib", true) })
	t.Run("legacy replacement", func(t *testing.T) { testVersionedOverlay(t, "example.org/fork", true) })
}

func testVersionedOverlay(t *testing.T, path string, legacy bool) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	dir := t.TempDir()
	app := filepath.Join(dir, "app")
	proxy := filepath.Join(dir, "proxy")
	goCmd := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "go", args...)
		cmd.Dir = app
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	// Old releases have a .mod on the proxy but no go.mod in the source zip.
	prefix := filepath.Join(proxy, path, "@v", "v1.0.0")
	mod := "module " + path + "\n"
	writeOverlayFile(t, prefix+".mod", mod)
	writeOverlayFile(t, prefix+".info", `{"Version":"v1.0.0","Time":"2020-01-01T00:00:00Z"}`)
	src := filepath.Join(dir, "src")
	writeOverlayFile(t, filepath.Join(src, "lib.go"), "package lib\n")
	if !legacy {
		writeOverlayFile(t, filepath.Join(src, "go.mod"), mod)
	}
	var buf bytes.Buffer
	if err := zip.CreateFromDir(&buf, module.Version{Path: path, Version: "v1.0.0"}, src); err != nil {
		t.Fatal(err)
	}
	writeOverlayFile(t, prefix+".zip", buf.String())
	for _, key := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(key, dir)
	}
	t.Setenv("GOPROXY", "file://"+filepath.ToSlash(proxy))
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOMODCACHE", filepath.Join(dir, "modcache"))
	gomod := "module example.org/app\ngo 1.26.0\nrequire example.org/lib v1.0.0\n"
	if path != "example.org/lib" {
		gomod += "replace example.org/lib => " + path + " v1.0.0\n"
	}
	writeOverlayFile(t, filepath.Join(app, "go.mod"), gomod)
	goCmd("mod", "download", "example.org/lib")
	orig := goCmd("list", "-f", "{{.Dir}}", "example.org/lib")
	// Go makes extracted modules read-only. Allow TempDir to remove our fixture.
	t.Cleanup(func() {
		if err := os.Chmod(filepath.Join(dir, "modcache", path+"@v1.0.0"), 0700); err != nil {
			t.Error(err)
		}
	})
	work := filepath.Join(dir, "go.work")
	writeOverlayFile(t, work, "go 1.26.0\nuse ./app\n")
	for _, tc := range []struct{ mode, root string }{{"off", app}, {work, dir}} {
		t.Setenv("GOWORK", tc.mode)
		writeOverlayFile(t, filepath.Join(tc.root, ".hf/aop/example.org/lib/bind.go"), "package lib\n")
		if tc.mode == "off" {
			if _, err := NewOverlay(app, []string{"-modfile=go.mod"}); err == nil || !strings.Contains(err.Error(), "-modfile") {
				t.Fatalf("missing module file conflict: %v", err)
			}
		}
		o, err := NewOverlay(app, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer o.Close()
		if o.BindingRoot() != tc.root || o.original["example.org/lib"] != orig {
			t.Fatalf("binding root %s, source %v", o.BindingRoot(), o.original)
		}
		flags, err := o.Flags(nil)
		if err != nil {
			t.Fatal(err)
		}
		got := goCmd("list", flags[0], "-f", "{{.Dir}} {{.GoFiles}}", "example.org/lib")
		if legacy {
			dst := goCmd("list", flags[0], "-f", "{{.Dir}}", "example.org/lib")
			for _, root := range []string{orig, dst} {
				if _, err := os.Stat(filepath.Join(root, "go.mod")); !os.IsNotExist(err) {
					t.Fatalf("wrote a go.mod into %s: %v", root, err)
				}
			}
		}
		if strings.Contains(got, orig) || !strings.Contains(got, virtualBinding) || !strings.Contains(got, virtualRuntime) {
			t.Errorf("GOWORK=%s: %s", tc.mode, got)
		}
		if got := goCmd("list", "-f", "{{.Dir}}", "example.org/lib"); got != orig {
			t.Fatalf("changed original module: %s", got)
		}
		if err := os.Remove(filepath.Join(tc.root, ".hf/aop/example.org/lib/bind.go")); err != nil {
			t.Fatal(err)
		}
	}
}
