package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComponentGraph(t *testing.T) {
	root := t.TempDir()
	var units []SourcePackage
	add := func(name, imports string) {
		t.Helper()
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "entry.go"), []byte("package fixture\n"+imports), 0600); err != nil {
			t.Fatal(err)
		}
		units = append(units, SourcePackage{Dir: dir, ImportPath: "example.org/" + name, GoFiles: []string{"entry.go"}})
	}
	ref := func(name string) string { return "//hyperf:component\nimport _ \"example.org/" + name + "\"\n" }
	add("modules/app", ref("left")+ref("right")+"import _ \"example.org/plain\"\n")
	add("left", ref("shared"))
	add("right", ref("shared"))
	add("shared", strings.Replace(ref("leaf"), "//hyperf:", "//hyperf: ", 1))
	add("leaf", "")
	add("plain", ref("unselected"))
	selected, err := components(root, units)
	if err != nil || len(selected) != 4 || selected["example.org/leaf"] != "example.org/shared/entry.go:2" {
		t.Fatal(selected, err)
	}
	add("modules/explicit", ref("shared"))
	selected, err = components(root, units)
	if err != nil || len(selected) != 4 || selected["example.org/shared"] != "modules/explicit/entry.go:2" {
		t.Fatal(selected, err)
	}
	add("modules/duplicate", ref("shared"))
	if _, err = components(root, units); err == nil || !strings.Contains(err.Error(), "duplicate component") {
		t.Fatal(err)
	}
}

func TestComponentGraphErrors(t *testing.T) {
	root := t.TempDir()
	write := func(dir, body string) SourcePackage {
		path := filepath.Join(root, dir)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "file.go"), []byte("package p\n"+body), 0600); err != nil {
			t.Fatal(err)
		}
		return SourcePackage{Dir: path, ImportPath: "example.org/" + dir, GoFiles: []string{"file.go"}}
	}
	local := write("modules/start", "//hyperf:component\nimport _ \"example.org/a\"\n")
	for name, reason := range map[string]string{"missing": "missing component", "modules/start": "already scanned"} {
		dep := write("a", "//hyperf:component\nimport _ \"example.org/"+name+"\"\n")
		if _, err := components(root, []SourcePackage{local, dep}); err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatal(name, err)
		}
	}
}
