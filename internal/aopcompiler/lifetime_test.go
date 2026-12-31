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
func Write(p a.Point){ next(p) }
func next(p a.Point){ _ = p.Proceed() }
`)
	src := strings.Replace(accessSample, `import (`, `import ("sample/ext"; `, 1)
	writeOverlayFile(t, filepath.Join(dir, "good/app.go"), strings.Replace(src, "// access", `defer ext.Read(p)`, 1))
	if _, err := inspectPlans(dir, nil, "./good"); err != nil {
		t.Fatal(err)
	}
	writeOverlayFile(t, filepath.Join(dir, "bad/app.go"), strings.Replace(src, "// access", `defer ext.Write(p)`, 1))
	if _, err := inspectPlans(dir, nil, "./bad"); err == nil || !strings.Contains(err.Error(), "cannot defer") {
		t.Fatalf("expected imported helper write to be rejected, got %v", err)
	}
}
