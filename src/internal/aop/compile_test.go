package aop

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func importConfig(t *testing.T) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "list", "-export", "-f", "packagefile {{.ImportPath}}={{.Export}}", "context", "errors", RuntimePath)
	data, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(t.TempDir(), "importcfg")
	if err := os.WriteFile(cfg, data, 0600); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func runWoven(t *testing.T, src string, extra ...string) {
	t.Helper()
	dir := bindingModule(t, "main.go", src)
	args := []string{"-importcfg", importConfig(t), filepath.Join(dir, "main.go")}
	for i, text := range extra {
		path := filepath.Join(dir, "extra"+strconv.Itoa(i)+".go")
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	err := Compile("main", dir, args, func(got []string) error {
		// go run requires all named files in one directory. Unmodified
		// files and the generated compiler inputs can be in different ones.
		outDir := filepath.Join(dir, "woven")
		if err := os.Mkdir(outDir, 0700); err != nil {
			return err
		}
		for _, arg := range got {
			if !strings.HasSuffix(arg, ".go") {
				continue
			}
			data, err := os.ReadFile(arg)
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(outDir, filepath.Base(arg)), data, 0600); err != nil {
				return err
			}
		}
		cmd := exec.CommandContext(t.Context(), "go", "run", ".")
		cmd.Dir = outDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("run woven package: %v\n%s", err, out)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

const sample = `package sample
import (
 "context"
 a "github.com/hyperf/hf/src/aop"
)
type ID int64
func Check(c context.Context,p a.Point)error{
 _,_=a.Arg[ID](p,"id")
 _,_=a.Result[string](p,0)
 return p.Proceed()
}
//hyperf:aspect Check
func Read(ctx context.Context,id ID)(string,error){return "",nil}
`

func TestBadBindings(t *testing.T) {
	cfg := importConfig(t)
	for _, tc := range []struct{ name, from, to, want string }{
		{"removed directive", "//hyperf:aspect Check", "//hyperf:repeat Check", "use //hyperf:aspect"},
		{"renamed", "id ID)", "tenant ID)", `missing parameter "id"`},
		{"named", "id ID)", "id int64)", `parameter "id" has type int64`},
		{"returns", "Result[string]", "Result[bool]", "result 0 has type string, got bool"},
		{"index", "p,0", "p,1", "business result 1 is out of range"},
		{"negative", "p,0", "p,-1", "business result -1 is out of range"},
		{"read type", "Arg[ID]", "Arg[string]", "got string"},
		{"wrong key", `p,"id"`, `p,"tenant"`, `missing parameter "tenant"`},
		{"context type", `p,"id"`, `p,"ctx"`, `parameter "ctx" has type context.Context`},
		{"context write type", `_,_=a.Arg[ID](p,"id")`, `_=a.SetArg(p,"ctx",1)`, `parameter "ctx" has type context.Context`},
		{"dynamic arg", `_,_=a.Arg[ID](p,"id")`, `k:="id"; _,_=a.Arg[ID](p,k)`, "constant parameter name"},
		{"dynamic result", `_,_=a.Result[string](p,0)`, `i:=0; _,_=a.Result[string](p,i)`, "constant result index"},
		{"dynamic write", `_,_=a.Arg[ID](p,"id")`, `k:="id"; _=a.SetArg(p,k,ID(3))`, "constant parameter name"},
		{"dynamic output", `_,_=a.Result[string](p,0)`, `i:=0; _=a.SetResult(p,i,"")`, "constant result index"},
		{"alias", `_,_=a.Arg[ID](p,"id")`, `q:=p; _,_=a.Arg[ID](q,"id")`, "use Point directly"},
		{"capture", `_,_=a.Arg[ID](p,"id")`, `func(){k:="id"; _,_=a.Arg[ID](p,k)}()`, "constant parameter name"},
		{"helper", `_,_=a.Arg[ID](p,"id")`, `func(q a.Point){_,_=a.Arg[ID](q,"id")}(p)`, "use Point directly"},
		{"function value", `_,_=a.Arg[ID](p,"id")`, `get:=a.Arg[ID,a.Point]; _,_=get(p,"id")`, "use Point directly"},
		{"method value", "return p.Proceed()", "next:=p.Proceed; return next()", "direct synchronous call"},
		{"async method", "return p.Proceed()", "go p.Proceed(); return nil", "direct synchronous call"},
		{"async setter", "return p.Proceed()", `go a.SetArg(p,"id",ID(1)); return nil`, "synchronous"},
		{"async capture", "return p.Proceed()", "go func(){p.Proceed()}(); return nil", "synchronous"},
		{"saved capture", "return p.Proceed()", "next:=func(){p.Proceed()}; next(); return nil", "synchronous"},
		{"no receiver", `_,_=a.Arg[ID](p,"id")`, `_,_=a.Receiver[ID](p)`, "no receiver"},
		{"conflict", `_,_=a.Arg[ID](p,"id")`, `_,_=a.Arg[ID](p,"id"); _=a.SetArg(p,"id","bad")`, "got string"},
		{"inferred type", `_,_=a.Arg[ID](p,"id")`, `_=a.SetArg(p,"id",1)`, "got int"},
		{"write type", `_,_=a.Arg[ID](p,"id")`, `_=a.SetResult(p,0,1)`, "got int"},
		{"orphan", "//hyperf:aspect Check", "//hyperf:aspect Check\n", "must precede"},
		{"missing name", "//hyperf:aspect Check", "//hyperf:aspect", "needs a package function name"},
		{"before point", "//hyperf:aspect Check", "//hyperf:before Check", "Point advice requires Around or //hyperf:aspect"},
		{"direct recover", "return \"\",nil", "_=(recover)(); return \"\",nil", "direct recover"},
		{"typo", "aspect Check", "aspect Chekc", "expected a different function"},
		{"twice", "//hyperf:aspect Check", "//hyperf:aspect Check\n//hyperf:aspect Check", "duplicate advice"},
		{"priority", "aspect Check", "aspect Check priority=high", "expected priority"},
		{"variadic", "id ID)", "id ...ID)", "parameter \"id\" has type []"},
		{"no error", "(string,error){return \"\",nil}", "string{return \"\"}", "last result"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := strings.Replace(sample, tc.from, tc.to, 1)
			badSource(t, cfg, data, tc.want)
		})
	}
	badSource(t, cfg, sample+`
//hyperf:aspect Check
func Other(ctx context.Context, id ID)(bool,error){return true,nil}
`, "Check on Other")
	badSource(t, cfg, sample+`
func CheckReceiver(ctx context.Context, p a.Point) error {
 _,_=a.Receiver[*ID](p)
 return p.Proceed()
}
//hyperf:aspect CheckReceiver
func (ID) Value(ctx context.Context)error{return nil}
`, "receiver has type")
}

func TestCoexistsWithOtherHyperfDirectives(t *testing.T) {
	const src = `package sample
type Svc struct{}
//hyperf:provide
func NewSvc() *Svc { return &Svc{} }

func Trim(name *string) {}

//hyperf:route GET /users
//hyperf:before Trim
func (s *Svc) List(name string) string { return name }
`
	file := filepath.Join(t.TempDir(), "coexist.go")
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	var generated string
	err := Compile("sample", moduleRoot(t, file), []string{file}, func(args []string) error {
		data, err := os.ReadFile(args[len(args)-1])
		if err != nil {
			return err
		}
		generated = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error coexisting with //hyperf:provide and //hyperf:route: %v", err)
	}
	if !strings.Contains(generated, "Trim(&") || strings.Contains(generated, "NewSvc") {
		t.Fatalf("unexpected generated wrapper:\n%s", generated)
	}
}

func TestBadTypedAdvice(t *testing.T) {
	cfg := importConfig(t)
	for _, tc := range []struct{ sig, kind, want string }{
		{"(other int)", "before", "missing parameter"},
		{"(left, right context.Context)", "before", "multiple context.Context"},
		{"(id context.Context)", "before", `parameter "id" is int, cannot bind`},
		{"(id string)", "before", "cannot bind"},
		{"(id int) bool", "before", "before must return"},
		{"(id int) error", "aspect", "Around requires aop.Point"},
		{"(next func() error) error", "aspect", "p.Proceed()"},
		{"(id int,next func(context.Context) error) error", "aspect", "p.ProceedContext(ctx)"},
	} {
		decl := `package sample
import ("context"; _ "github.com/hyperf/hf/src/aop")
func Hook` + tc.sig + `{panic("unreachable")}
//hyperf:` + tc.kind + ` Hook
func Run(ctx context.Context,id int)error{return nil}
`
		badSource(t, cfg, decl, tc.want)
	}
}

func TestUnsafeTargets(t *testing.T) {
	badSource(t, "", `package sample
var nil error
func Guard() error {return nil}
//hyperf:before Guard
func Run() error {return nil}
`, "shadows predeclared nil")
	badSource(t, "", `package sample
//hyperf:before B
func A(){}
//hyperf:before A
func B(){}
`, "woven function as advice")
}

func TestShadowedSignatureBuiltins(t *testing.T) {
	const shadowedLocal = `package sample
type string int
type byte = string
func Hook(x *string, y *byte){}
//hyperf:before Hook
func Run(x string, y byte) (string, byte) { return x, y }
`
	src := filepath.Join(t.TempDir(), "local.go")
	if err := os.WriteFile(src, []byte(shadowedLocal), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Compile("sample", moduleRoot(t, src), []string{src}, func([]string) error { return nil }); err != nil {
		t.Fatalf("unexpected error for local named/alias type shadowing builtin: %v", err)
	}

	const unnamedIface = `package sample
func Hook(c *interface{ Close() error }){}
//hyperf:before Hook
func Run(c interface{ Close() error }) error { return c.Close() }
`
	ifaceSrc := filepath.Join(t.TempDir(), "iface.go")
	if err := os.WriteFile(ifaceSrc, []byte(unnamedIface), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Compile("sample", moduleRoot(t, ifaceSrc), []string{ifaceSrc}, func(args []string) error {
		cmd := exec.CommandContext(t.Context(), "go", append([]string{"tool", "compile", "-o", filepath.Join(t.TempDir(), "sample.a")}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("compiled unnamed interface wrapper failed: %v\n%s", err, out)
		}
		return nil
	}); err != nil {
		t.Fatalf("weaving unnamed interface failed: %v", err)
	}

	const unsafeTarget = `package sample
import u "unsafe"
var unsafe = 1
func Hook(p *u.Pointer){}
//hyperf:before Hook
func Run(p u.Pointer) []u.Pointer { return []u.Pointer{p} }
`
	unsafeSrc := filepath.Join(t.TempDir(), "unsafe_ok.go")
	if err := os.WriteFile(unsafeSrc, []byte(unsafeTarget), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Compile("sample", moduleRoot(t, unsafeSrc), []string{unsafeSrc}, func(args []string) error {
		cmd := exec.CommandContext(t.Context(), "go", append([]string{"tool", "compile", "-o", filepath.Join(t.TempDir(), "sample.a")}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("compiled unsafe.Pointer wrapper failed: %v\n%s", err, out)
		}
		return nil
	}); err != nil {
		t.Fatalf("weaving unsafe.Pointer failed: %v", err)
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "shadow.go", `package sample
type Box[T interface{}] struct{}
type AliasBox[T interface{}] = Box[T]
var error = 1
var int = 2
var any = 3
var byte = 4
var unsafe = 5
`, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := (&types.Config{}).Check("sample", fset, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
	u := &unit{fset: fset, pkg: pkg}
	box := pkg.Scope().Lookup("Box").Type().(*types.Named)
	boxInt, err := types.Instantiate(nil, box, []types.Type{types.Typ[types.Int]}, false)
	if err != nil {
		t.Fatal(err)
	}
	aliasBox := pkg.Scope().Lookup("AliasBox").Type().(*types.Alias)
	aliasBoxInt, err := types.Instantiate(nil, aliasBox, []types.Type{types.Typ[types.Int]}, false)
	if err != nil {
		t.Fatal(err)
	}
	errType := types.Universe.Lookup("error").Type()
	closeSig := types.NewSignatureType(nil, nil, nil, nil, types.NewTuple(types.NewVar(0, nil, "", errType)), false)
	ifaceMethod := types.NewInterfaceType([]*types.Func{types.NewFunc(0, pkg, "Close", closeSig)}, nil)
	ifaceMethod.Complete()
	ifaceEmbedded := types.NewInterfaceType(nil, []types.Type{errType})
	ifaceEmbedded.Complete()
	structField := types.NewStruct([]*types.Var{types.NewField(0, pkg, "n", types.Typ[types.Int], false)}, nil)
	for _, tc := range []struct {
		name string
		typ  types.Type
		want string
	}{
		{"error", errType, "shadows predeclared error"},
		{"any", types.Universe.Lookup("any").Type(), "shadows predeclared any"},
		{"byte slice", types.NewSlice(types.Universe.Lookup("byte").Type()), "shadows predeclared byte"},
		{"generic named arg", boxInt, "shadows predeclared int"},
		{"generic alias arg", aliasBoxInt, "shadows predeclared int"},
		{"struct field", structField, "shadows predeclared int"},
		{"unnamed interface method", ifaceMethod, "shadows predeclared error"},
		{"unnamed interface embedded", ifaceEmbedded, "shadows predeclared error"},
		{"map value", types.NewMap(types.Typ[types.String], types.Typ[types.Int]), "shadows predeclared int"},
		{"func result", closeSig, "shadows predeclared error"},
		{"unsafe pointer", types.Typ[types.UnsafePointer], ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := u.checkEmittedType(tc.typ)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

func badSource(t *testing.T, cfg, data, want string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "bad.go")
	if err := os.WriteFile(src, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	err := Compile("sample", moduleRoot(t, src), []string{"-importcfg", cfg, src}, func([]string) error {
		t.Fatal("compiler received invalid bindings")
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "bad.go:") || !strings.Contains(err.Error(), want) {
		t.Fatalf("want %q, got %v\n%s", want, err, data)
	}
}

func moduleRoot(t *testing.T, src string) string {
	t.Helper()
	root := filepath.Dir(src)
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module sample\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestBeforeNeedsNoRuntime(t *testing.T) {
	const data = `package rename
type service struct{}

func Trim(name *string){}
//hyperf:before Trim
func (*service) Run(name string)string{return name}
`
	src := filepath.Join(t.TempDir(), "input.go")
	if err := os.WriteFile(src, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	var staged string
	err := Compile("rename", moduleRoot(t, src), []string{src}, func(args []string) error {
		files := args[2:]
		if len(files) != 2 || files[0] == src {
			t.Fatal(files)
		}
		staged = files[0]
		for _, file := range files {
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(f.Imports) > 0 {
				t.Fatal("unexpected runtime dependency")
			}
			for n := range ast.Preorder(f) {
				if fn, ok := n.(*ast.FuncDecl); ok && fn.Recv != nil && fn.Name.Name != "Run" {
					t.Fatal("extra method", fn.Name)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(staged); !os.IsNotExist(err) {
		t.Fatal("leftover source", err)
	}
	if got, err := os.ReadFile(src); err != nil || !bytes.Equal(got, []byte(data)) {
		t.Fatal("original changed", err)
	}
}

func TestHashModuleScope(t *testing.T) {
	const module = "example.org/app"
	root := t.TempDir()
	writeFile := func(dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	scopeOf := func(dir string) string {
		t.Helper()
		var buf bytes.Buffer
		if err := HashModuleScope(&buf, module, dir); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}

	var missing bytes.Buffer
	if err := HashModuleScope(&missing, module, root); err == nil {
		t.Fatal("expected error when root go.mod is missing")
	}

	writeFile(root, "go.mod", "module example.org/app\n\ngo 1.26.0\n")
	base := scopeOf(root)
	if base != "" {
		t.Fatalf("expected empty scope without nested modules, got %q", base)
	}

	writeFile(root, "go.mod", "module example.org/app\n\ngo 1.26.0\n\n// example.org/app/commented\nrequire example.org/other v1.0.0\nreplace example.org/other => ../other\n")
	if got := scopeOf(root); got != base {
		t.Fatalf("unrelated go.mod edit changed scope: %q != %q", got, base)
	}

	writeFile(root, "go.mod", "module example.org/app\n\ngo 1.26.0\n\nrequire example.org/app/ext v0.0.0\nreplace example.org/app/ext => ../ext\n")
	withSelfReplace := scopeOf(root)
	if withSelfReplace == base || !strings.Contains(withSelfReplace, "replace example.org/app/ext => ../ext") {
		t.Fatalf("expected self-prefixed replace in scope, got %q", withSelfReplace)
	}
	writeFile(root, "go.mod", "module example.org/app\n\ngo 1.26.0\n")

	for _, dir := range []string{".hidden", "vendor/ext", "node_modules/pkg"} {
		full := filepath.Join(root, dir)
		if err := os.MkdirAll(full, 0700); err != nil {
			t.Fatal(err)
		}
		writeFile(full, "go.mod", "module example.org/ignored\n")
	}
	if got := scopeOf(root); got != base {
		t.Fatalf("ignored directories changed scope: %q != %q", got, base)
	}

	for _, name := range []string{"zeta", "alpha"} {
		full := filepath.Join(root, name)
		if err := os.MkdirAll(full, 0700); err != nil {
			t.Fatal(err)
		}
		writeFile(full, "go.mod", "module example.org/app/"+name+"\n")
	}
	wantSiblings := "submod:5:alpha\nsubmod:4:zeta\n"
	if got := scopeOf(root); got != wantSiblings {
		t.Fatalf("want %q, got %q", wantSiblings, got)
	}

	if err := os.MkdirAll(filepath.Join(root, "fakesub", "go.mod"), 0700); err != nil {
		t.Fatal(err)
	}
	realDeep := filepath.Join(root, "fakesub", "real")
	if err := os.MkdirAll(realDeep, 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(realDeep, "go.mod", "module example.org/app/fakesub/real\n")
	withFakeDir := scopeOf(root)
	if !strings.Contains(withFakeDir, "submod:12:fakesub/real\n") || strings.Contains(withFakeDir, "submod:7:fakesub\n") {
		t.Fatalf("directory named go.mod mishandled: %q", withFakeDir)
	}

	deep := filepath.Join(root, "alpha", "deep")
	if err := os.MkdirAll(deep, 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(deep, "go.mod", "module example.org/app/alpha/deep\n")
	if got := scopeOf(root); got != withFakeDir {
		t.Fatalf("nested module under alpha changed root scope: %q != %q", got, withFakeDir)
	}

	if err := os.Remove(filepath.Join(root, "alpha", "go.mod")); err != nil {
		t.Fatal(err)
	}
	if got := scopeOf(root); !strings.Contains(got, "submod:10:alpha/deep\n") {
		t.Fatalf("expected alpha/deep submodule after removing alpha/go.mod, got %q", got)
	}

	if runtime.GOOS != "windows" {
		ext := t.TempDir()
		writeFile(ext, "go.mod", "module example.org/app/linked\n")
		if err := os.Symlink(ext, filepath.Join(root, "linked")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(root, "go.mod"), filepath.Join(root, "filelink")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(root, "nonexistent"), filepath.Join(root, "dangling")); err != nil {
			t.Fatal(err)
		}
		withLink := scopeOf(root)
		if !strings.Contains(withLink, "submod:6:linked\n") {
			t.Fatalf("expected symlinked submodule in scope, got %q", withLink)
		}
		symRoot := filepath.Join(t.TempDir(), "rootlink")
		if err := os.Symlink(root, symRoot); err != nil {
			t.Fatal(err)
		}
		if got := scopeOf(symRoot); got != withLink {
			t.Fatalf("symlinked root produced different scope:\ngot:  %q\nwant: %q", got, withLink)
		}
	}
}

func TestHasUsageAndOverlayOwnership(t *testing.T) {
	root := t.TempDir()
	writeFile := func(rel, body string) string {
		t.Helper()
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return full
	}
	writeFile("go.mod", "module example.org/app\n\ngo 1.26.0\n")
	writeFile("testdata/fixture.go", "package fixture\n//hyperf:before X\nfunc F(){}\n")
	writeFile("_ignored/a.go", "package ignored\n//hyperf:aspect X\nfunc F(){}\n")
	writeFile("submod/go.mod", "module example.org/app/submod\n")
	writeFile("submod/a.go", "package submod\n//hyperf:before X\nfunc F(){}\n")
	writeFile("pkg/a_test.go", "package pkg\n//hyperf:before X\nfunc F(){}\n")

	if used, err := HasUsage(root, false); err != nil || used {
		t.Fatalf("HasUsage(includeTests=false) = (%v, %v), want (false, nil)", used, err)
	}
	if used, err := HasUsage(root, true); err != nil || !used {
		t.Fatalf("HasUsage(includeTests=true) = (%v, %v), want (true, nil)", used, err)
	}
	writeFile("pkg/real.go", "package pkg\n//hyperf:before X\nfunc Real(){}\n")
	if used, err := HasUsage(root, false); err != nil || !used {
		t.Fatalf("HasUsage with real directive = (%v, %v), want (true, nil)", used, err)
	}

	// An overlaid temp file sorting before a local Go file must not cause
	// Compile to skip weaving even when the overlaid file contains "Bind".
	overlayDir := t.TempDir()
	overlayFile := filepath.Join(overlayDir, "000_hf_app_help.go")
	if err := os.WriteFile(overlayFile, []byte("package sample\nconst helpSummary = \"Bind routes\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	localSrc := writeFile("main.go", "package sample\nfunc Trim(s *string){}\n//hyperf:before Trim\nfunc Run(s string) string { return s }\n")
	woven := false
	err := Compile("sample", root, []string{overlayFile, localSrc}, func(args []string) error {
		for _, arg := range args {
			if filepath.Base(arg) == "hf_entries.go" {
				woven = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Compile with leading overlay file failed: %v", err)
	}
	if !woven {
		t.Fatal("leading overlay file caused Compile to skip weaving")
	}

	// InspectDir rejects unknown commands upfront.
	if _, err := InspectDir(root, "bogus", "./...", "Run"); err == nil || !strings.Contains(err.Error(), "unsupported inspect command") {
		t.Fatalf("expected unsupported inspect command error, got %v", err)
	}
}

func TestShadowedBooleanOption(t *testing.T) {
	badSource(t, "", `package sample
const true = false
func Hook(flag bool) {}
//hyperf:before Hook flag=true
func Run() {}
`, "shadows boolean literal true")
}

// Request public type data, which may be separate from the compiler archive.
func helperExport(t *testing.T, dir string) string {
	t.Helper()
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	data := "module sample/helper\ngo 1.26.0\nrequire github.com/hyperf/hf v0.0.0\nreplace github.com/hyperf/hf => " + strconv.Quote(filepath.ToSlash(root)) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "list", "-export", "-f", "{{.Export}}", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func TestNestedPointResults(t *testing.T) {
	runWoven(t, `package main
import a "github.com/hyperf/hf/src/aop"

func pair() (int, string, error) { return 7, "body", a.ErrStarted }
func inner(p a.Point) {
	if p.Proceed() != a.ErrStarted { panic("missing downstream error") }
	if err := a.SetResult(p, 1, "inner"); err != nil { panic(err) }
}
func outer(p a.Point) error {
	if p.Proceed() != a.ErrStarted { panic("void advice lost the error") }
	if n, ok := a.Result[int](p, 0); !ok || n != 7 { panic("first result") }
	if s, ok := a.Result[string](p, 1); !ok || s != "inner" { panic("second result") }
	return a.SetResult(p, 0, 8)
}
var _ = a.Require(a.Bind(pair, a.Around(outer, 2), a.Around(inner, 1)))
func main() {
	if n, s, err := pair(); n != 8 || s != "inner" || err != nil { panic("wrong return values") }
}
`)
}
