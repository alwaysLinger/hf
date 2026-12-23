package scaffold

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, name, data string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func setup(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	write(t, "go.mod", "module example.org/hgc\n")
}

func TestCreate(t *testing.T) {
	setup(t)
	for _, mode := range []string{"kit", "manual"} {
		dir := filepath.Join("apps", mode)
		if err := New(dir, mode); err != nil {
			t.Fatal(err)
		}
		if read(t, dir+"/rules.go") != "package main\n" || !strings.Contains(read(t, dir+"/main.go"), "engine.Main(routes())") {
			t.Fatal("unexpected starter")
		}
		if !strings.Contains(read(t, dir+"/GUIDE.md"), "func Archive(") {
			t.Fatal("missing example")
		}
		write(t, dir+"/rules.go", "untouchable")
		if err := New(dir, mode); !errors.Is(err, fs.ErrExist) || read(t, dir+"/rules.go") != "untouchable" {
			t.Errorf("new must not overwrite an existing directory, got %v", err)
		}
	}
	if read(t, "apps/kit/routes.txt") != basic || read(t, "apps/kit/zz_routes.go") != header+read(t, "apps/manual/routes.go") {
		t.Error("starter specs differ")
	}
	if !strings.Contains(read(t, "apps/kit/routes_test.go"), "//go:embed routes.txt zz_routes.go") {
		t.Error("missing test guard")
	}
	if err := Gen("apps/manual"); err == nil {
		t.Fatal("gen accepted manual package")
	}
}

func TestGenerateAndCheck(t *testing.T) {
	setup(t)
	if err := New("app", "kit"); err != nil {
		t.Fatal(err)
	}
	if err := Check("app"); err != nil {
		t.Fatal(err)
	}
	old := read(t, "app/"+output)
	write(t, "app/rules.go", "package main\n// hand-written\n")
	write(t, "app/"+source, basic+"action archive Archive\n")
	if err := Check("app"); err == nil || !strings.Contains(err.Error(), "stale") || read(t, "app/"+output) != old {
		t.Fatalf("check must reject stale output without writing: %v", err)
	}
	if err := Gen("app"); err != nil {
		t.Fatal(err)
	}
	got := read(t, "app/"+output)
	info, err := os.Stat("app/" + output)
	if err != nil {
		t.Fatal(err)
	}
	if err := Gen("app"); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat("app/" + output)
	if err != nil || !os.SameFile(info, after) || read(t, "app/"+output) != got || !strings.Contains(got, "Rule: Archive") {
		t.Fatal("gen must be idempotent")
	}
	if err := Check("app"); err != nil {
		t.Fatal(err)
	}
	write(t, "app/"+source, basic+"action create Bad")
	if err := Gen("app"); err == nil || !strings.Contains(err.Error(), "routes.txt:5") || read(t, "app/"+output) != got {
		t.Fatalf("invalid declaration must leave previous output alone: %v", err)
	}
	if err := Check("app"); err == nil || !strings.Contains(err.Error(), "routes.txt:5") {
		t.Fatalf("check accepted invalid declaration: %v", err)
	}
	if read(t, "app/rules.go") != "package main\n// hand-written\n" {
		t.Fatal("a rule changed")
	}
	write(t, "app/"+source, basic)
	write(t, "app/"+output, old+"// edited\n")
	if err := Check("app"); err == nil {
		t.Fatal("check accepted edited output")
	}
	if err := os.Remove("app/" + output); err != nil {
		t.Fatal(err)
	}
	if err := Check("app"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing output: %v", err)
	}
	if err := Gen("app"); err != nil || read(t, "app/"+output) != old {
		t.Fatalf("failed to restore generated file: %v", err)
	}
}

func TestBoundaries(t *testing.T) {
	outside := t.TempDir()
	setup(t)
	if err := os.Mkdir("other", 0755); err != nil {
		t.Fatal(err)
	}
	write(t, "other/go.mod", "module other\n")
	for _, dir := range []string{"", ".", "..", "other/nested", filepath.Join(outside, "app")} {
		if err := New(dir, "kit"); err == nil {
			t.Errorf("unexpectedly created %q", dir)
		}
	}
	if err := New("unknown", "v2"); err == nil {
		t.Fatal("unknown mode accepted")
	}
	if err := os.Symlink(outside, "linked"); err == nil {
		if err := New("linked/app", "kit"); err == nil {
			t.Fatal("created outside through symlink")
		}
	}
	write(t, "go.mod", "module some.other/module\n")
	if err := New("forbidden", "kit"); err == nil {
		t.Fatal("wrong module accepted")
	}
}
