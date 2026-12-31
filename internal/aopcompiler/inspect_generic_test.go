package aopcompiler

import (
	"go/version"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInspectGenericTargets(t *testing.T) {
	dir := t.TempDir()
	testModule(t, dir)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	writeOverlayFile(t, filepath.Join(dir, "source.go"), `package sample
import (
	"context"
	a "github.com/hyperf/hf/aop"
	tm "time"
	"html/template"
	"sample/names"
)
type HTML = template.Template
type ID = int
type Other int
type Mark struct{ N int }
type Store[T any] struct{}
func (*Store[T]) Get() {}
func Edit(n int) int {return n}
type edit struct{}
func (*edit) Process(_ context.Context,p a.Point) error {
	a.SetArg(p, "n", a.Arg[int](p, "n"))
	a.SetResult(p, 4)
	return nil
}
var _=a.Weave(Edit,a.WithAspect(&edit{}))
func Load[T any]() {}
func Free[T any]() {}
func Duration[T ~int64]() {}
var _ = a.Weave(Duration[tm.Duration], a.WithAspect(a.Func(common)))
func (*Store[T]) Unused() {}
func WrappedTarget() {}
var _ = a.Weave(WrappedTarget, a.WithAspect(&names.Wrapped{}))
func WrappedByListener() {}
var _ = a.Weave(WrappedByListener, a.WithAnnotation(names.Notice{}))
func ByType[T any]() {}
var _ = a.Weave(ByType[template.Template], a.WithAspect(a.Func(common)))
func common(_ context.Context, p a.Point) error {return p.Proceed()}
func exact(_ context.Context, p a.Point) error {_,_ = a.Annotation[Mark](p); return p.Proceed()}
var _=a.Weave(Load[int],a.WithAspect(a.Func(exact)),a.WithAnnotation(Mark{N:1}))
var _=a.Weave(Load[bool],a.WithAnnotation(Mark{}))
var _=a.Weave((*Store[tm.Duration]).Get,a.WithAspect(a.Func(exact)))
`)
	writeOverlayFile(t, filepath.Join(dir, "alias.go"), `package sample
import ("text/template"; a "github.com/hyperf/hf/aop")
type Text = template.Template
var _ = a.Weave(ByType[template.Template], a.WithAspect(a.Func(exact)))
`)
	writeOverlayFile(t, filepath.Join(dir, "names/base.go"), `package names
import ("context"; a "github.com/hyperf/hf/aop")
type Guard struct{}
func (Guard) Process(_ context.Context, p a.Point) error { return p.Proceed() }
`)
	writeOverlayFile(t, filepath.Join(dir, "names/wrapped.go"), `package names
import a "github.com/hyperf/hf/aop"
type Wrapped struct{ Guard }
type Alias = *Wrapped
type Notice struct{}
func New() Alias {return &Wrapped{}}
var _ = a.OnAnnotation[Notice](New())
`)
	writeOverlayFile(t, filepath.Join(dir, "other/other.go"), `package other
import ("context"; a "github.com/hyperf/hf/aop")
func Load[T any]() {}
func unrelated(_ context.Context, p a.Point) error {return p.Proceed()}
var _=a.Weave(Load[string],a.WithAspect(a.Func(unrelated)))
`)
	writeOverlayFile(t, filepath.Join(dir, "method.go"), `//go:build go1.27

package sample
import a "github.com/hyperf/hf/aop"
func (*Store[T]) At[V any]() {}
var _ = a.Weave(a.Match("Store.At"),a.WithAspect(a.Func(common)))
var _ = a.Weave((*Store[int]).At[string],a.WithAspect(a.Func(exact)))
func (*Store[T]) Only[V any]() {}
var _ = a.Weave((*Store[bool]).Only[int],a.WithAspect(a.Func(exact)))
`)
	plans, err := inspectPlans(dir, nil, "./...")
	if err != nil {
		t.Fatal(err)
	}
	check := func(cmd, query string, want ...string) {
		t.Helper()
		// Generating a wrapper rewrites the AST. Give each preview a fresh plan.
		var out string
		var err error
		if cmd == "preview" {
			out, err = InspectDir(dir, cmd, "./...", query)
		} else {
			out, err = inspect(plans, cmd, "./...", query)
		}
		if err != nil {
			t.Errorf("%s %q: %v", cmd, query, err)
			return
		}
		for _, part := range want {
			if !strings.Contains(out, part) {
				t.Errorf("%s %q missing %q:\n%s", cmd, query, part, out)
			}
		}
	}
	check("explain", "sample.Load", "Load[int]", "Load[bool]", "metadata only", "exact")
	check("explain", "Edit", "read/write n int", "write [0] int")
	check("usages", "edit", "sample.Edit")
	check("explain", "WrappedTarget", "Wrapped", "names/base.go:")
	check("usages", "Wrapped", "sample/names.Wrapped", "sample.WrappedTarget", "sample.WrappedByListener")
	check("usages", "sample/names.Wrapped", "sample.WrappedTarget", "sample.WrappedByListener")
	check("explain", "ByType", "ByType[html/template.Template]", "ByType[text/template.Template]", "use distinct import aliases")
	check("usages", "exact", "ByType[text/template.Template]")
	check("usages", "common", "ByType[html/template.Template]")
	check("explain", "Load[ID]", "exact", "read annotation sample.Mark")
	check("explain", "Store[tm.Duration].Get", "exact")
	check("usages", "exact", "sample.Load[int]", "Store[tm.Duration]")
	check("usages", "Mark", "Load[bool]", "Load[int]")
	check("preview", "Load[int]", "Case0Meta =", "annSlot0 =", "// Annotation")
	check("preview", "Load[bool]", "metadata only")
	for query, want := range map[string]string{
		"sample.Load[template.Template]": "ambiguous type arguments",
		"Duration[tm.Time]":              "does not satisfy",
		"Duration[tm.Other]":             "undefined: tm.Other",
		"Free[":                          "syntax",
		"Free[int]":                      "is not woven",
		"Free[Missing]":                  "cannot resolve type arguments",
		"Store[int].Unused":              "is not woven",
		"Store[Missing].Unused":          "cannot resolve type arguments",
		"Free":                           "no woven target",
		"sample.Load[":                   "syntax",
		"sample.Load[Missing]":           "type arguments",
		"sample/other.Load[Missing]":     "type arguments",
		"sample.Load[Other]":             "not woven",
		"Load":                           "ambiguous",
	} {
		if _, err := inspect(plans, "explain", "./...", query); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: expected %q, got %v", query, want, err)
		}
	}

	// Cross-file import aliases & non-1.27 receiver aliases (run on Go 1.26+).
	pairDir := t.TempDir()
	testModule(t, pairDir)
	writeOverlayFile(t, filepath.Join(pairDir, "a.go"), `package sample
import "time"
var _ = time.Second
func Pair[T, U any]() {}
`)
	writeOverlayFile(t, filepath.Join(pairDir, "b.go"), `package sample
import ("context"; tm "time"; "net/url"; a "github.com/hyperf/hf/aop")
func tracePair(_ context.Context, p a.Point) error { return p.Proceed() }
var _ = a.Weave(Pair[tm.Time, url.URL], a.WithAspect(a.Func(tracePair)))
type Store[T any] struct{}
func (*Store[T]) Get() {}
type IntStore = Store[int]
type Alias = *IntStore
type Box[T any] = Store[T]
type Svc struct{}
func (*Svc) Run() {}
type PtrSvc = *Svc
var _ = a.Weave((*IntStore).Get, a.WithAspect(a.Func(tracePair)))
var _ = a.Weave((*Svc).Run, a.WithAspect(a.Func(tracePair)))
`)
	pairPlans, err := inspectPlans(pairDir, nil, ".")
	if err != nil {
		t.Fatal(err)
	}
	usagesOut, err := inspect(pairPlans, "usages", ".", "tracePair")
	if err != nil {
		t.Fatal(err)
	}
	var targetQuery string
	for line := range strings.Lines(usagesOut) {
		head, _, _ := strings.Cut(strings.TrimSpace(line), "  ")
		if strings.HasPrefix(head, "sample.Pair[") {
			targetQuery = head
			break
		}
	}
	if targetQuery != "sample.Pair[tm.Time, url.URL]" {
		t.Fatalf("usages output %q, want sample.Pair[tm.Time, url.URL]:\n%s", targetQuery, usagesOut)
	}
	if _, err := inspect(pairPlans, "explain", ".", targetQuery); err != nil {
		t.Fatalf("explain %q: %v", targetQuery, err)
	}
	if _, err := InspectDir(pairDir, "preview", ".", targetQuery); err != nil {
		t.Fatalf("preview %q: %v", targetQuery, err)
	}
	t.Run("gen cross-file alias", func(t *testing.T) {
		t.Chdir(pairDir)
		if _, err := Generate(".", targetQuery, "struct", "PairGuard", true); err != nil {
			t.Fatalf("gen --dry-run %q: %v", targetQuery, err)
		}
	})
	for _, query := range []string{"IntStore.Get", "(*IntStore).Get", "Alias.Get", "Box.Get", "Box[int].Get", "PtrSvc.Run"} {
		out, err := inspect(pairPlans, "explain", ".", query)
		if err != nil || !strings.Contains(out, "tracePair") {
			t.Errorf("explain %q: err=%v\n%s", query, err, out)
		}
		if _, err := InspectDir(pairDir, "preview", ".", query); err != nil {
			t.Errorf("preview %q: %v", query, err)
		}
	}
	for _, bad := range []string{"(*Alias).Get", "(*PtrSvc).Run"} {
		if _, err := inspect(pairPlans, "explain", ".", bad); err == nil || !strings.Contains(err.Error(), "already a pointer") {
			t.Errorf("expected pointer-alias error for %q, got %v", bad, err)
		}
	}

	if version.Compare(runtime.Version(), "go1.27") < 0 {
		return
	}
	check("explain", "Store.Only", "(*Store[bool]).Only[int]", "exact")
	check("explain", "Store.At", "Store.At ", "(*Store[int]).At[string]", "common", "exact")
	check("explain", "(*Store[int]).At[string]", "common", "exact")
	check("explain", "Store[bool].At[string]", "common")
	check("preview", "Store.At", "Case0Meta =", "body0Meta =")
	check("usages", "common", "Store.At ", "(*Store[int]).At[string]")
	if err := Sync(dir, ".", "sync", nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "method.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"// Target: Store.At", "// Target: (*Store[int]).At[string]", "common (priority=0) -> exact (priority=0)", "// Target: (*Store[bool]).Only[int]", "Case0Meta ="} {
		if !strings.Contains(string(data), part) {
			t.Errorf("snapshot missing %q:\n%s", part, data)
		}
	}
	if err := Sync(dir, ".", "check", nil); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(filepath.Join(dir, "source.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"html/template", "text/template"} {
		if !strings.Contains(string(data), "// Target: ByType["+path+".Template]") {
			t.Errorf("missing snapshot for %s", path)
		}
	}
	writeOverlayFile(t, filepath.Join(dir, "unique.go"), `package sample
import tt "text/template"
type Unique = tt.Template
`)
	plans, err = inspectPlans(dir, nil, "./...")
	if err != nil {
		t.Fatal(err)
	}
	check("usages", "exact", "ByType[tt.Template]")
	check("explain", "ByType[tt.Template]", "exact")

	// Go 1.27 generic method on value receiver via receiver type aliases.
	writeOverlayFile(t, filepath.Join(pairDir, "recv_alias.go"), `//go:build go1.27

package sample
import a "github.com/hyperf/hf/aop"
func (Store[T]) Load[V any]() {}
var _ = a.Weave(Alias.Load[string], a.WithAspect(a.Func(tracePair)))
`)
	pairPlans, err = inspectPlans(pairDir, nil, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"Store[int].Load[string]", "IntStore.Load[string]", "Alias.Load[string]", "Box[int].Load[string]"} {
		out, err := inspect(pairPlans, "explain", ".", query)
		if err != nil || !strings.Contains(out, "tracePair") {
			t.Errorf("explain %q: err=%v\n%s", query, err, out)
		}
		if _, err := InspectDir(pairDir, "preview", ".", query); err != nil {
			t.Errorf("preview %q: %v", query, err)
		}
	}
}
