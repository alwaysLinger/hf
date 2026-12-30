package compiler

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCallScopeResolution(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	root := t.TempDir()
	write := func(file, body string) {
		t.Helper()
		path := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	framework, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	write("go.mod", fmt.Sprintf(`module example.org/app

go 1.26.0

require github.com/hyperf/hf v0.0.0
replace github.com/hyperf/hf => %q
`, framework))
	write("modules/store/shared.go", `package store
type Memo struct{}
func (*Memo) ID() int { return 1 }
func NewMemo() *Memo { return &Memo{} }
type View struct{ Shared *Memo }
func NewView(m *Memo) *View { return &View{m} }
`)
	write("modules/access/providers.go", `package access
import (
 "context"
 "example.org/app/modules/store"
 "github.com/hyperf/hf/di"
)
type Memo = store.Memo
type Current = di.Scoped[*Memo]
type Deferred = di.Lazy[*Memo]
type Reader interface { ID() int }
//hyperf:provide scoped 100
func Each(ctx context.Context) *Memo { return &Memo{} }
//hyperf:provide scoped
func EachReader(ctx context.Context) Reader { return &Memo{} }
//hyperf:provide lazy
func Later() *Memo { return &Memo{} }
`)
	const entry = `package app
import "example.org/app/modules/access"
`
	for _, tc := range []struct {
		name, source string
		want         []string
	}{
		{"direct", `import "context"
//hyperf:command show
func Show(context.Context, []string, *access.Memo) (string, error) { return "", nil }
`, []string{"ambiguous", "app.Show", "store.NewMemo", "modules/store/shared.go:", "access.Each", "*di.Scoped["}},
		{"interface", `import "context"
//hyperf:command show
func Show(context.Context, []string, access.Reader) (string, error) { return "", nil }
`, []string{"ambiguous", "app.Show", "store.NewMemo", "modules/store/shared.go:", "access.EachReader", "*di.Scoped["}},
		{"scoped alias", `//hyperf:provide
func Duplicate() *access.Current { return nil }
`, []string{"duplicate binding", "app.Duplicate", "access.Each"}},
		{"lazy alias", `//hyperf:provide
func Duplicate() *access.Deferred { return nil }
`, []string{"duplicate binding", "app.Duplicate", "access.Later"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write("modules/app/entry.go", entry+tc.source)
			_, err := Generate(root, false)
			if err == nil {
				t.Fatal("generated conflicting bindings")
			}
			for _, want := range append(tc.want, "modules/app/entry.go:", "modules/access/providers.go:") {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("missing %q in %v", want, err)
				}
			}
		})
	}
	// The same registrations remain valid when the command explicitly
	// requests the wrappers and a startup constructor takes the shared Memo.
	// A different interface with the same methods has no exact scoped match.
	write("modules/app/entry.go", entry+`import "context"
type OtherReader interface { ID() int }
//hyperf:command show
func Show(context.Context, []string, *access.Current, *access.Deferred, OtherReader) (string, error) { return "", nil }
`)
	if _, err := Generate(root, false); err != nil {
		t.Fatal(err)
	}
	if _, err := run(root, "build", "-buildvcs=false", "./wired", "./modules/..."); err != nil {
		t.Fatal(err)
	}
}
