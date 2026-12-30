package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Compare declarations from independently compiled modules, including a
// consumer-facing signature in a third package.
func TestTypeReexport(t *testing.T) {
	t.Setenv("GOPROXY", "off")
	fixture := func(aliases, model, foreign string) *surface {
		t.Helper()
		root := t.TempDir()
		files := map[string]string{
			"go.mod":         "module " + module + "\n\ngo 1.26.0\n",
			"store/store.go": "package store\n" + aliases,
			"consumer/db.go": "package consumer\nimport item \"" + module + "/" + foreign + "\"\nfunc Save(x *item.Item) {}",
		}
		if model != "" {
			files["store/model/item.go"] = "package model\n" + model
		}
		for path, body := range files {
			name := filepath.Join(root, path)
			if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(name, []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
		}
		api, err := inspect(root)
		if err != nil {
			t.Fatal(err)
		}
		return api
	}
	const decl = "type Item struct { ID, Value int }\nfunc (*Item) Save() error { return nil }"
	const forward = "import \"" + module + "/store/model\"\ntype Item = model.Item"
	before := fixture(decl, "", "store")
	after := fixture(forward, decl, "store/model")
	if err := compatible(before, after); err != nil {
		t.Fatal(err)
	}
	if err := compatible(fixture(decl, decl, "store"), after); err == nil {
		t.Fatal("merged two formerly distinct named types")
	}
	if !strings.Contains(string(after.snapshot()), "type Item = store/model.Item") {
		t.Fatal("snapshot lost the actual alias")
	}
	for name, change := range map[string]string{
		"receiver": strings.Replace(decl, "Save", "Write", 1),
		"field":    strings.Replace(decl, "Value int", "Value int64", 1),
		"position": strings.Replace(decl, "ID, Value", "Value, ID", 1),
	} {
		if err := compatible(before, fixture(forward, change, "store/model")); err == nil {
			t.Errorf("accepted changed %s", name)
		}
	}
	if err := compatible(before, fixture(strings.Replace(forward, " = ", " ", 1), decl, "store/model")); err == nil {
		t.Fatal("accepted a distinct named type")
	}
	if err := compatible(before, fixture(strings.Replace(forward, "model.Item", "model.Other", 1), decl+"\ntype Other struct { ID, Value int }\nfunc (*Other) Save() error {return nil}", "store/model")); err == nil {
		t.Fatal("accepted alias to unrelated type with matching shape")
	}
	if err := compatible(before, fixture(forward+"\ntype Other = model.Item", decl, "store/model")); err != nil {
		t.Fatal("unexpected rejection of an additive alias", err)
	}
}
