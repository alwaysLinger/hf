package aop

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestAdviceStampScope(t *testing.T) {
	src := filepath.Join(t.TempDir(), "policy.go")
	check := func(args ...string) {
		t.Helper()
		if err := CompilePackage("example.org/lib", nil, args, func(updated []string) error {
			if !slices.Equal(updated, args) {
				t.Errorf("unrelated package received a stamp: %v", updated)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	// The standard library must bypass even source and importcfg reads.
	check("-std", "-importcfg", "absent", src)
	if err := os.WriteFile(src, []byte(`package policy
import "context"
type Invocation = context.Context
func Wrap(p Invocation) error { return p.Err() }
`), 0600); err != nil {
		t.Fatal(err)
	}
	check("-importcfg", importConfig(t), src)
}

func TestPointSignatureCandidates(t *testing.T) {
	for _, tc := range []struct {
		name, declaration, fn string
		want                  bool
	}{
		{"simple", "", "func Wrap(s string) error", false},
		{"unrelated", "type T struct{}", "func Wrap(p T)", false},
		{"alias", "type T = facade.Invocation", "func Wrap(p T)", true},
		{"dot", "", "import . \"example.org/facade\"\nfunc Wrap(p Invocation)", true},
		{"second", "", "func Wrap(ctx Context, p facade.Invocation)", true},
		{"generic", "", "func Wrap(p facade.Invocation[T])", true},
		{"method", "", "func (R) Wrap(p facade.Invocation)", true},
		{"generic method", "", "func (R[T]) Wrap(p T)", true},
		{"generic pointer", "", "func (*R[T]) Wrap(p T)", true},
		{"ordinary method", "", "func (R) Wrap(p int)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var files []*ast.File
			for _, src := range []string{tc.declaration, tc.fn} {
				f, err := parser.ParseFile(token.NewFileSet(), "", "package p\n"+src, parser.SkipObjectResolution)
				if err != nil {
					t.Fatal(err)
				}
				files = append(files, f)
			}
			if got := mayExportPoint(files); got != tc.want {
				t.Fatalf("mayExportPoint = %t, want %t", got, tc.want)
			}
		})
	}
}
