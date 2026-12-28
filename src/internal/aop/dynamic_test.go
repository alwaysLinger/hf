package aop

import (
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDynamicOptionsAndContextFreeRules(t *testing.T) {
	cfg := importConfig(t)
	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{
			name: "BindWithContext rejects context-free target",
			src: `package sample
import a "github.com/hyperf/hf/src/aop"
func Log(x int) {}
func Add(x int) int { return x }
var _ = a.BindWithContext(Add, a.Before(Log))
`,
			want: "BindWithContext requires first parameter to be context.Context",
		},
		{
			name: "BindWithContext with Match rejects mixed targets",
			src: `package sample
import ("context"; a "github.com/hyperf/hf/src/aop")
func Log() {}
func RunA(ctx context.Context) {}
func RunB() {}
var _ = a.BindWithContext(a.Match("Run*"), a.Before(Log))
`,
			want: "BindWithContext requires first parameter to be context.Context",
		},
		{
			name: "ProceedContext rejected on context-free target",
			src: `package sample
import ("context"; a "github.com/hyperf/hf/src/aop")
func Wrap(p a.Point) { _ = p.ProceedContext(context.Background()) }
func Add(x int) int { return x }
var _ = a.Bind(Add, a.Around(Wrap))
`,
			want: "Point.ProceedContext requires first parameter to be context.Context",
		},
		{
			name: "error Point rejected on non-error target",
			src: `package sample
import a "github.com/hyperf/hf/src/aop"
func Wrap(p a.Point) error { return p.Proceed() }
func Add(x int) int { return x }
var _ = a.Bind(Add, a.Around(Wrap))
`,
			want: "last result must be error",
		},
		{
			name: "context Point rejected on non-context target",
			src: `package sample
import ("context"; a "github.com/hyperf/hf/src/aop")
func Wrap(ctx context.Context, p a.Point) { _ = p.Proceed() }
func Add(x int) int { return x }
var _ = a.Bind(Add, a.Around(Wrap))
`,
			want: "first parameter must be context.Context",
		},
		{
			name: "typed next(context.Context) rejected on non-context target",
			src: `package sample
import ("context"; a "github.com/hyperf/hf/src/aop")
func Wrap(next func(context.Context) int) int { return next(context.Background()) }
func Add(x int) int { return x }
var _ = a.Bind(Add, a.Around(Wrap))
`,
			want: "next(context.Context) requires first target parameter to be context.Context",
		},
		{
			name: "WithFunc rejects nil provider",
			src: `package sample
import a "github.com/hyperf/hf/src/aop"
func Audit(p a.Point, event string) { _ = p.Proceed() }
func Run() {}
var _ = a.Bind(Run, a.Around(Audit).WithFunc("event", (func() string)(nil)))
`,
			want: "non-nil func() T",
		},
		{
			name: "WithMetaFunc rejects nil provider",
			src: `package sample
import a "github.com/hyperf/hf/src/aop"
func Audit(p a.Point, event string) { _ = p.Proceed() }
func Run() {}
var _ = a.Bind(Run, a.Around(Audit).WithMetaFunc("event", (func(a.Meta) string)(nil)))
`,
			want: "non-nil func(aop.Meta) T",
		},
		{
			name: "WithFunc rejects mismatched return type",
			src: `package sample
import a "github.com/hyperf/hf/src/aop"
func Audit(p a.Point, event string) { _ = p.Proceed() }
func Run() {}
func num() int { return 1 }
var _ = a.Bind(Run, a.Around(Audit).WithFunc("event", num))
`,
			want: "provider returns int, cannot bind to string",
		},
		{
			name: "WithFunc rejects mismatched Lazy element type",
			src: `package sample
import a "github.com/hyperf/hf/src/aop"
func Audit(p a.Point, event a.Lazy[string]) { _ = p.Proceed() }
func Run() {}
func num() int { return 1 }
var _ = a.Bind(Run, a.Around(Audit).WithFunc("event", num))
`,
			want: "provider returns int, want string",
		},
		{
			name: "WithFunc cannot shadow business parameter",
			src: `package sample
import a "github.com/hyperf/hf/src/aop"
func Audit(p a.Point, x string) { _ = p.Proceed() }
func Run(x int) {}
func val() string { return "v" }
var _ = a.Bind(Run, a.Around(Audit).WithFunc("x", val))
`,
			want: `option "x" would hide a business parameter`,
		},
		{
			name: "non-error target rejects shadowed panic",
			src: `package sample
import a "github.com/hyperf/hf/src/aop"
var panic = 1
func Wrap(p a.Point) { _ = p.Proceed() }
func Add(x int) int { return x }
var _ = a.Bind(Add, a.Around(Wrap))
`,
			want: "shadows predeclared panic",
		},
		{
			name: "out-of-range result index on non-error target",
			src: `package sample
import a "github.com/hyperf/hf/src/aop"
func Wrap(p a.Point) { _ = p.Proceed(); _, _ = a.Result[int](p, 1) }
func Add(x int) int { return x }
var _ = a.Bind(Add, a.Around(Wrap))
`,
			want: "business result 1 is out of range",
		},
		{
			name: "stray WithFunc outside Bind rejected",
			src: `package sample
import a "github.com/hyperf/hf/src/aop"
func noop() {}
func val() string { return "" }
func bad() { _ = a.Before(noop).WithFunc("x", val) }
`,
			want: "package-level",
		},
		{
			name: "stray WithMetaFunc outside Bind rejected",
			src: `package sample
import a "github.com/hyperf/hf/src/aop"
func noop() {}
func val(a.Meta) string { return "" }
func bad() { _ = a.Before(noop).WithMetaFunc("x", val) }
`,
			want: "package-level",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			badSource(t, cfg, tc.src, tc.want)
		})
	}
}

func TestCrossPackageUnexportedOptionTypeAndIndirectWithFunc(t *testing.T) {
	cfg := importConfig(t)
	dir := t.TempDir()
	helperSrc := filepath.Join(dir, "helper.go")
	helperArchive := filepath.Join(dir, "helper.a")
	const helperCode = `package helper
import a "github.com/hyperf/hf/src/aop"
type secret string
var H a.Hook
func MakeMeta(a.Meta) secret { return "s" }
func Watch(p a.Point, s a.Lazy[secret]) { _ = p.Proceed() }
func BeforeLazy(n a.Lazy[int]) {}
`
	if err := os.WriteFile(helperSrc, []byte(helperCode), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "tool", "compile", "-p", "sample/helper", "-pack", "-importcfg", cfg, "-o", helperArchive, helperSrc)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile helper: %v\n%s", err, out)
	}
	baseCfg, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	combinedCfg := filepath.Join(dir, "importcfg")
	if err := os.WriteFile(combinedCfg, append(baseCfg, []byte("packagefile sample/helper="+helperArchive+"\n")...), 0600); err != nil {
		t.Fatal(err)
	}

	t.Run("indirect WithFunc without direct runtime import", func(t *testing.T) {
		badSource(t, combinedCfg, `package sample
import "sample/helper"
func val() string { return "x" }
func install() { _ = helper.H.WithFunc("k", val) }
`, "package-level")
	})

	t.Run("indirect WithMetaFunc without direct runtime import", func(t *testing.T) {
		badSource(t, combinedCfg, `package sample
import "sample/helper"
func install() { _ = helper.H.WithMetaFunc("k", helper.MakeMeta) }
`, "package-level")
	})

	t.Run("checkEmittedType rejects foreign unexported type", func(t *testing.T) {
		foreign := types.NewPackage("example.com/other", "other")
		secretObj := types.NewTypeName(0, foreign, "secret", nil)
		secretType := types.NewNamed(secretObj, types.Typ[types.String], nil)
		u := &unit{pkg: types.NewPackage("sample", "sample")}
		if err := u.checkEmittedType(secretType); err == nil || !strings.Contains(err.Error(), "unexported") {
			t.Fatalf("want unexported error, got %v", err)
		}
		localObj := types.NewTypeName(0, u.pkg, "local", nil)
		localType := types.NewNamed(localObj, types.Typ[types.String], nil)
		if err := u.checkEmittedType(localType); err != nil {
			t.Fatalf("unexpected error for local unexported type: %v", err)
		}
	})
}
