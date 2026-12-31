package aopcompiler

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPointCallbackLifetime(t *testing.T) {
	cfg := importConfig(t)
	for _, tc := range []struct{ body, extra string }{
		{`context.AfterFunc(ctx, func(){ _ = p.Meta() })`, ""},
		{`q := p; context.AfterFunc(ctx, func(){ _ = q.Proceed() })`, ""},
		{`run(func(){ _ = p.Meta() })`, `func run(f func()){ go f() }`},
		{`run(func(){ _ = p.Meta() })`, `var saved func(); func run(f func()){ saved = f }`},
		{`run(func(){ _ = p.Meta() })`, `func run(f func()){ go func(){ f() }() }`},
		{`run(func(){ _ = p.Meta() })`, `func run(f func()){ pass(f) }; func pass(f func()){ go f() }`},
		{`run:=func(f func()){f()}; run(func(){ _ = p.Meta() })`, ""},
		{`func(f func()){ go f() }(func(){ _ = p.Meta() })`, ""},
		{`var s Store; s.Remember(func(){ _=p.Meta() })`, `type Store struct{}; func (Store) Remember(f func()){ go f() }`},
	} {
		t.Run(tc.body, func(t *testing.T) {
			badSource(t, cfg, strings.Replace(accessSample, "// access", tc.body, 1)+"\n"+tc.extra, "synchronous")
		})
	}
	for _, body := range []string{
		`run(func(){ _=p.Meta() })`, `(func(fn func()){ fn() })(func(){ _=p.Meta() })`,
		`go func(string){}(p.Meta().Method)`,
	} {
		plans := planSample(t, cfg, strings.Replace(accessSample, "// access", body, 1)+"\n"+`func run(f func()){ if f!=nil {f()} }`)
		if plans[0].hooks[0].dynamic {
			t.Fatalf("synchronous callback should not require dynamic slots: %s", body)
		}
	}
}

func TestPointCannotEscapeAsValue(t *testing.T) {
	cfg := importConfig(t)
	const src = `package sample
import ("context"; a "github.com/hyperf/hf/aop")
type Alias = a.Point
var saved Alias
func Trace(ctx context.Context, p a.Point) error {
	// access
	return nil
}
func Read(payload any) any { return payload }
var _ = a.Require(a.Weave(Read, a.WithAspect(a.Func(Trace))))
`
	for _, body := range []string{
		`saved = func() (q a.Point) { q = p; return }(); defer saved.Proceed()`,
		`v := p; saved = func() (q Alias) { func(){ q = v }(); return }()`,
		`a.SetValue[any](p, p)`,
		`v := p; a.SetResult[any](p, 0, v)`,
		`var v Alias = p; key := "payload"; a.SetArg[any](p, key, (v))`,
	} {
		t.Run(body, func(t *testing.T) {
			badSource(t, cfg, strings.Replace(src, "// access", body, 1), "cannot store Point")
		})
	}
	planSample(t, cfg, strings.Replace(src, "// access", `var v Alias; func(){ v = p }(); a.SetValue[any](p, v.Meta())`, 1))
}

func TestPointDeferredOpaqueCalls(t *testing.T) {
	cfg := importConfig(t)
	for _, tc := range []struct{ body, extra string }{
		{`setter := a.SetValue[int]; defer setter(p, 99)`, ""},
		{`setter := a.SetResult[int]; defer setter(p, 0, 99)`, ""},
		{`setter := a.SetArg[ID]; defer setter(p, "id", 99)`, ""},
		{`mutate := change; defer mutate(p)`, `func change(q a.Point){ _ = q.Proceed() }`},
		{`f := a.Point.Proceed; defer f(p)`, ""},
		{`defer func(){ f := a.Point.Proceed; _ = f(p) }()`, ""},
		{`defer func(q ...a.Point){ _ = q[0].Proceed() }(p)`, ""},
		{`defer many(p)`, `func many(q ...a.Point){ _ = q[0].Proceed() }`},
		{`defer helper(p)`, `func helper(q a.Point){f:=a.Point.Proceed; _=f(q)}`},
		{`defer h.Apply(p)`, `var h interface{Apply(a.Point)}`},
	} {
		t.Run(tc.body, func(t *testing.T) {
			badSource(t, cfg, strings.Replace(accessSample, "// access", tc.body, 1)+"\n"+tc.extra, "cannot defer")
		})
	}
}

func TestPointDeferredImportedHelper(t *testing.T) {
	dir := t.TempDir()
	testModule(t, dir)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	writeOverlayFile(t, filepath.Join(dir, "ext/ext.go"), `package ext
import a "github.com/hyperf/hf/aop"
func Read(p a.Point){ _ = p.Meta() }
func ReadTag[T any](p a.Point){ _, _ = a.Annotation[T](p) }
func WriteTag[T any](p a.Point){ ReadTag[T](p); a.SetValue(p, 1) }
func Write(p a.Point){ next(p) }
func next(p a.Point){ _ = p.Proceed() }
`)
	src := strings.Replace(accessSample, `import (`, `import ("sample/ext"; `, 1) + `
type Tag struct{ Label string }
func logTag[T any](p a.Point){ defer ext.ReadTag[T](p) }
`
	for _, tc := range []struct{ name, body, want string }{
		{"read", `defer ext.Read(p); defer ext.ReadTag[Tag](p); logTag[Tag](p)`, ""},
		{"invalid", `defer ext.ReadTag[int](p)`, "Annotation requires a named struct"},
		{"write", `defer ext.Write(p)`, "cannot defer Proceed"},
		{"genericwrite", `defer ext.WriteTag[Tag](p)`, "cannot defer SetValue"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeOverlayFile(t, filepath.Join(dir, tc.name, "app.go"), strings.Replace(src, "// access", tc.body, 1))
			_, err := inspectPlans(dir, nil, "./"+tc.name)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}
