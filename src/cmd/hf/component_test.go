package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bundle "github.com/huangdijia/hyperf-go/src"
	"github.com/huangdijia/hyperf-go/src/internal/compiler"
)

func TestM15Components(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	root := filepath.Join(t.TempDir(), "consumer")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(bundle.Create(root, "example.org/app"))
	must(run([]string{"generate", root}))
	read := func(path string) []byte {
		t.Helper()
		b, e := os.ReadFile(filepath.Join(root, path))
		must(e)
		return b
	}
	previous, code := read("wired/manifest.json"), read("wired/zz_hyperf.gen.go")
	unchanged := func() {
		t.Helper()
		if !bytes.Equal(previous, read("wired/manifest.json")) || !bytes.Equal(code, read("wired/zz_hyperf.gen.go")) {
			t.Fatal("changed previous assembly")
		}
	}
	for _, path := range []string{"../bad", "example.org/bad@v1", "example.org/...", "-flag", "fmt"} {
		if err := run([]string{"component", "add", path, root}); err == nil {
			t.Fatal("invalid registration", path)
		}
		unchanged()
		if dirs, _ := filepath.Glob(filepath.Join(root, "modules", "hfcomponent_*")); len(dirs) > 0 {
			t.Fatal("partial component registration", dirs)
		}
	}
	child := filepath.Join(root, "modules", "integration")
	must(os.Mkdir(child, 0755))
	write := func(src string) {
		t.Helper()
		must(os.WriteFile(filepath.Join(child, "entry.go"), []byte("package integration\n"+src+"\n"), 0644))
	}
	const prefix = `
type Store interface{ Size() int }
type A struct{}
func (*A) Size()int{return 1}
type B struct{}
func (*B) Size()int{return 2}
`
	for _, tc := range []struct{ source, reason string }{
		{prefix + `//hyperf:bind Missing
func NewA()*A{return &A{}}`, "unknown interface"},
		{prefix + `//hyperf:bind Store
func Wrong()*int{return new(int)}`, "does not implement"},
		{prefix + `//hyperf:bind Store
func NewA()*A{return &A{}}
//hyperf:bind Store
func NewB()*B{return &B{}}`, "duplicate binding"},
		{prefix + `type Alias=A
func NewA()*A{return &A{}}
//hyperf:provide
func Duplicate()*Alias{return &Alias{}}`, "duplicate binding"},
		{prefix + `func NewA()*A{return &A{}}
func NewB()*B{return &B{}}
//hyperf:boot
func Accept(Store)error{return nil}`, "ambiguous"},
		{prefix + `//hyperf:bind Store
func NewA(Store)*A{return &A{}}`, "dependency cycle"},
		{prefix + `//hyperf:provide scoped
func NewA()*A{return &A{}}`, "needs context.Context first"},
		{`import "context"
` + prefix + `//hyperf:provide scoped
func NewA(context.Context)*A{return &A{}}
func NewB(*A)*B{return &B{}}`, "cannot capture scoped"},
		{`//hyperf:component
import "fmt"
var _ = fmt.Print`, "blank import"},
		{`//hyperf:component
import _ "fmt"
//hyperf:component
import _ "fmt"`, "duplicate component"},
	} {
		write(tc.source)
		if _, err := compiler.Generate(root, false); err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Fatalf("expected %q, got %v", tc.reason, err)
		}
		unchanged()
	}
	t.Log("bad imports, alias collisions, ambiguity, cycles and scoped capture rejected; assembly unchanged")
	// A dependency can expose an alias without exposing an internal package.
	plugin := filepath.Join(root, "plugin")
	internal := filepath.Join(plugin, "internal", "api")
	must(os.MkdirAll(internal, 0755))
	must(os.WriteFile(filepath.Join(internal, "contract.go"), []byte("package api\ntype Store interface{Size()int}\n"), 0644))
	must(os.WriteFile(filepath.Join(plugin, "provider.go"), []byte(`package plugin
import "example.org/app/plugin/internal/api"
type Store = api.Store
func ConfigProvider()map[string]any{return nil}
type StoreImpl struct{}
func (*StoreImpl)Size()int{return 9}
//hyperf:bind Store
func NewStoreImpl()*StoreImpl{return &StoreImpl{}}
`), 0644))
	write(`import _ "example.org/app/plugin"`)
	plan, err := compiler.Generate(root, false)
	must(err)
	if len(plan.Components) != 0 {
		t.Fatal("plain imports must not activate providers")
	}
	id := "example.org/app/plugin"
	must(run([]string{"component", "add", id, root}))
	plan, err = compiler.Generate(root, true)
	must(err)
	if len(plan.Components) != 1 || plan.Components[0] != id {
		t.Fatal(plan.Components)
	}
	report, err := plan.Explain(id + ".NewStoreImpl")
	must(err)
	if !strings.Contains(report, "binds "+id+"/internal/api.Store") {
		t.Fatal(report)
	}
	if _, err := plan.Explain("not.known"); err == nil {
		t.Fatal("unknown symbol accepted")
	}
	dirs, _ := filepath.Glob(filepath.Join(root, "modules", "hfcomponent_*"))
	if len(dirs) != 1 {
		t.Fatal(dirs)
	}
	own := filepath.Join(dirs[0], "keep.txt")
	must(os.WriteFile(own, []byte("user data"), 0644))
	if err := run([]string{"component", "remove", id, root}); err == nil {
		t.Fatal("removed modified component")
	}
	if b, e := os.ReadFile(own); e != nil || string(b) != "user data" {
		t.Fatal("lost existing file")
	}
	must(os.Remove(own))
	must(run([]string{"component", "remove", id, root}))
	unchanged()
	t.Log("explicit discovery only; public alias of internal interface verified; modified registration preserved")
}
