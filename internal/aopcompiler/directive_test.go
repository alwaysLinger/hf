package aopcompiler

import (
	"go/token"
	"go/types"
	"strings"
	"testing"
)

func TestAnnotationDirective(t *testing.T) {
	const sourceText = `package sample
type Count int16
type Policy struct {
	Key, Extra string
	Limit Count
	Rate float32
	On bool
	Max int
	Mode uint32
	Bits uint8
	Hex float64
	Sep rune
}
//hyperf:route GET /demo
//hyperf:annotation Policy Key="one two" Extra=` + "`raw string`" + ` Limit=-100 Rate=+1.5 On=true Max=1_000 Mode=0o755 Bits=0b1010 Hex=0x1p2 Sep=','
func run[T any](x T) {}
`
	u := &unit{fset: token.NewFileSet(), files: []*source{{path: "sample.go", data: []byte(sourceText)}}}
	if err := u.check("sample", newDependencies(u.fset, nil, nil)); err != nil {
		t.Fatal(err)
	}
	targets, err := u.collect()
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || len(targets[0].annotations) != 1 {
		t.Fatalf("expected one annotation on run, got %+v", targets)
	}
	a := targets[0].annotations[0]
	if !types.Identical(a.typ, u.pkg.Scope().Lookup("Policy").Type()) || !strings.Contains(a.fields, `"one two"`) || !strings.Contains(a.fields, "-100") {
		t.Fatalf("incorrect annotation %#v", a)
	}
}

func TestDirectiveImports(t *testing.T) {
	for _, tc := range []struct{ imports, name, want string }{
		{`import _ "sample/a"`, "policy.Public", ""},
		{`import renamed "sample/a"; var _ renamed.Public`, "renamed.Public", ""},
		{`import "sample/a"; var _ policy.Public`, "policy.Public", ""},
		{`import "sample/a"; import _ "sample/a"; var _ policy.Public`, "policy.Public", ""},
		{`import _ "sample/a"; import _ "sample/b"`, "policy.Public", "ambiguous"},
		{`import _ "sample/a"`, "policy.private", "exported"},
		{`import _ "sample/a"`, "a.Public", "import"},
	} {
		t.Run(tc.imports+tc.name, func(t *testing.T) {
			code := "package sample\n" + tc.imports + "\n//hyperf:annotation " + tc.name + "\nfunc foo(){}\n"
			u := &unit{fset: token.NewFileSet(), files: []*source{{path: "src.go", data: []byte(code)}}}
			d := newDependencies(u.fset, nil, nil)
			for _, path := range []string{"sample/a", "sample/b"} {
				pkg := &unit{fset: u.fset, files: []*source{{path: path + ".go", data: []byte("package policy; type Public struct{}; type private struct{}")}}}
				if err := pkg.check(path, d); err != nil {
					t.Fatal(err)
				}
				d.source[path] = pkg
			}
			if err := u.check("sample", d); err != nil {
				t.Fatal(err)
			}
			targets, err := u.collect()
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("want %q, got %v", tc.want, err)
				}
				return
			}
			if err != nil || len(targets) != 1 || len(targets[0].annotations) != 1 || !types.Identical(targets[0].annotations[0].typ, d.source["sample/a"].pkg.Scope().Lookup("Public").Type()) {
				t.Fatalf("wrong annotation from %s (%v)", tc.imports, err)
			}
		})
	}
}

func TestInvalidDirectives(t *testing.T) {
	for _, kind := range []string{"before", "after", "aspect", "repeat"} {
		badSource(t, "", "package sample\n//hyperf:"+kind+" Trace\nfunc foo(){}\n", "aop.Weave")
	}
	const preamble = `package sample
type Inner struct{ Extra int }
type Policy struct { Inner; Max int8; Key string; private int }
type Count int
type Box[T any] struct{}
//hyperf:annotation `
	for _, tc := range []struct{ tag, want string }{
		{"Policy Key=1", "string"},
		{"Policy Max=128", "overflow"},
		{"Policy Max=time.Second", "literal"},
		{"Policy Max=1+1", "literal"},
		{"Policy Max=1 Max=2", "duplicate"},
		{"Policy Extra=1", "field"},
		{"Policy private=1", "exported"},
		{"Policy Key=\"abc\"Max=1", "whitespace"},
		{"Policy Key=\"abc", "literal"},
		{"Missing", "Missing"},
		{"Count", "struct"},
		{"Box", "type arguments"},
		{"Policy\n", "must precede"},
	} {
		t.Run(tc.tag, func(t *testing.T) { badSource(t, "", preamble+tc.tag+"\nfunc foo(){}\n", tc.want) })
	}
}
