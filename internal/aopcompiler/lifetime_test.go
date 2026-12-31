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

func TestPointImmediateClosureAlias(t *testing.T) {
	cfg := importConfig(t)
	const alias = `var r a.Point; func(q a.Point) { r = q }(p); `
	plans := planSample(t, cfg, strings.Replace(accessSample, "// access", alias+`_ = a.Arg[ID](r, "id")`, 1))
	h := plans[0].hooks[0]
	if h.dynamic || len(h.slots) != 1 || h.slots[0].name != "id" {
		t.Fatalf("enclosing local alias lost the static binding: %+v", h)
	}
	for _, tc := range []struct{ body, want string }{
		{alias + `defer r.Proceed()`, "cannot defer Proceed"},
		{alias + `go r.Proceed()`, "synchronous"},
		{alias + `saved = r`, "cannot store Point"},
		{`defer func(q a.Point) { q.Proceed() }(p)`, "cannot defer Proceed"},
		{`defer func(){ ` + alias + `r.Proceed() }()`, "cannot defer Proceed"},
		{`func() (r a.Point){ func(q a.Point){r = q}(p); return }()`, "cannot store Point"},
	} {
		badSource(t, cfg, strings.Replace(accessSample, "// access", tc.body, 1)+"\nvar saved a.Point", tc.want)
	}
}

func TestPointLocalCallbackLifetime(t *testing.T) {
	cfg := importConfig(t)
	const extra = `
var saved a.Point
func write(q a.Point) { defer a.SetValue(q, 10) }
func read(q a.Point) { _ = q.Meta() }
func readSlot(q a.Point) { _ = a.Arg[string](q, "id") }
func writeTyped[T any](q a.Point) { defer a.SetValue(q, *new(T)) }
type observer struct{}
func (observer) forward(q a.Point) { _ = q.Proceed() }
type callback func(a.Point)
func (f *callback) reset() { *f = read }
`
	for _, tc := range []struct{ body, want string }{
		{`cb := func(q a.Point){ defer a.SetValue(q, 10) }; cb(p)`, "cannot defer SetValue"},
		{`var cb = func(q a.Point){ defer q.Proceed() }; cb(p)`, "cannot defer Proceed"},
		{`cb := func(q a.Point){ saved = q }; cb(p)`, "cannot store Point"},
		{`cb := func(q a.Point){ go q.Proceed() }; cb(p)`, "synchronous"},
		{`cb := write; cb(p)`, "cannot defer SetValue"},
		{`var cb func(a.Point); cb = write; cb(p)`, "cannot defer SetValue"},
		{`cb := writeTyped[int]; f := (cb); f(p)`, "cannot defer SetValue"},
		{`cb := observer.forward; defer cb(observer{}, p)`, "cannot defer Proceed"},
		{`cb := func(q a.Point){ q.Proceed() }; cb(p); defer cb(p)`, "cannot defer Proceed"},
		{`cb := read; cb = read; defer cb(p)`, "cannot defer"},
		{`cb := readSlot; cb(p); readSlot(p)`, "parameter \"id\" has type"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			badSource(t, cfg, strings.Replace(accessSample, "// access", tc.body, 1)+extra, tc.want)
		})
	}
	for _, body := range []string{
		`cb := func(q a.Point){ defer q.Meta() }; cb(p)`,
		`cb := func(q a.Point){ _ = q.Meta() }; defer cb(p)`,
		`cb := read; { cb := write; _ = cb }; defer cb(p)`,
		`cb := write; cb = read; cb(p)`,
		`cb := write; func(){ cb = read }(); cb(p)`,
		`cb := write; for _, cb = range []func(a.Point){read} {}; cb(p)`,
		`cb := write; ref := &cb; *ref = read; cb(p)`,
		`var cb callback = write; cb.reset(); cb(p)`,
		`cb := read; cb(p)`,
		`cb := readSlot; cb(p)`, // A function value keeps target-specific checks dynamic.
	} {
		plans := planSample(t, cfg, strings.Replace(accessSample, "// access", body, 1)+extra)
		if !plans[0].hooks[0].dynamic {
			t.Fatalf("function value should keep dynamic slots: %s", body)
		}
	}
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
import ("context"; a "github.com/hyperf/hf/aop")
func Read(p a.Point){ _ = p.Meta() }
func ReadTag[T any](p a.Point){ _, _ = a.Annotation[T](p) }
func WriteTag[T any](p a.Point){ ReadTag[T](p); a.SetValue(p, 1) }
func Write(p a.Point){ next(p) }
func next(p a.Point){ _ = p.Proceed() }
func WovenRead(p a.Point){ _ = p.Meta() }
func noop(_ context.Context, p a.Point) error { return p.Proceed() }
var _ = a.Weave(WovenRead, a.WithAspect(a.Func(noop)))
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
		{"woven", `defer ext.WovenRead(p)`, "cannot verify helper body"},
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

func TestWovenHelperCannotBypassLifetimeChecks(t *testing.T) {
	cfg := importConfig(t)
	badSource(t, cfg, `package sample
import ("context"; a "github.com/hyperf/hf/aop")
func ReadMeta(p a.Point) { _ = p.Meta() }
func Target() {}
func aspect(_ context.Context, p a.Point) error {
	defer ReadMeta(p)
	return p.Proceed()
}
var _ = a.Weave(a.Match("*").Exclude("aspect"), a.WithAspect(a.Func(aspect)))
`, "cannot defer ReadMeta")

	badSource(t, cfg, `package sample
import ("context"; a "github.com/hyperf/hf/aop")
func Run(cb func()) { cb() }
func Target() {}
func aspect(_ context.Context, p a.Point) error {
	Run(func() { _ = p.Meta() })
	return p.Proceed()
}
var _ = a.Weave(a.Match("*").Exclude("aspect"), a.WithAspect(a.Func(aspect)))
`, "synchronous")
}
