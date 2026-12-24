package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bundle "github.com/huangdijia/hyperf-go/src"
)

func TestJobScaffold(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	root := filepath.Join(t.TempDir(), "shop")
	if err := bundle.Create(root, "example.org/shop"); err != nil {
		t.Fatal(err)
	}
	modules := filepath.Join(root, "modules")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	missing := func(name string) {
		t.Helper()
		if _, err := os.Lstat(filepath.Join(modules, name)); !os.IsNotExist(err) {
			t.Fatalf("left %s: %v", name, err)
		}
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		must(err)
		return data
	}
	must(run([]string{"generate", root}))
	manifest, assembly := filepath.Join(root, "wired", "manifest.json"), filepath.Join(root, "wired", "zz_hyperf.gen.go")
	before, code := read(manifest), read(assembly)
	unchanged := func() {
		t.Helper()
		if !bytes.Equal(before, read(manifest)) || !bytes.Equal(code, read(assembly)) {
			t.Fatal("changed previous assembly")
		}
	}
	hfjobs := filepath.Join(modules, "hfjobs")
	must(os.Mkdir(hfjobs, 0755))
	marker := filepath.Join(hfjobs, "notes.txt")
	must(os.WriteFile(marker, []byte("user"), 0600))
	if err := run([]string{"make", "job", "letter", root}); err == nil || !strings.Contains(err.Error(), "hfjobs") {
		t.Fatal("expected occupied hfjobs to block generation", err)
	}
	missing("job_letter")
	missing("hfjobs/entry.go")
	unchanged()
	if string(read(marker)) != "user" {
		t.Fatal("lost user file")
	}
	must(os.Rename(hfjobs, filepath.Join(modules, "zuser")))
	// Discover the conflict after resolving the missing registry. Both
	// scaffold directories must disappear on a failed second compile.
	user := filepath.Join(modules, "zuser", "entry.go")
	must(os.WriteFile(user, []byte(`package zuser
import "context"
//hyperf:command job:letter
func Existing(context.Context,[]string)(string,error){return "",nil}
`), 0644))
	if err := run([]string{"make", "job", "letter", root}); err == nil || !strings.Contains(err.Error(), "duplicate command") {
		t.Fatal("expected command conflict", err)
	}
	missing("job_letter")
	missing("hfjobs")
	unchanged()
	// A custom registry is shared without adding the default provider.
	must(os.WriteFile(user, []byte(`package zuser
import "github.com/huangdijia/hyperf-go/src/queue"
//hyperf:provide
func Custom() *queue.Registry {return new(queue.Registry)}
`), 0644))
	for _, kind := range []string{"job", "consumer", "command"} {
		must(run([]string{"make", kind, "letter", root}))
		missing("hfjobs")
	}
	must(run([]string{"check", root}))
	if !bytes.Contains(read(manifest), []byte("zuser.Custom")) {
		t.Fatal("missing custom provider")
	}
}
