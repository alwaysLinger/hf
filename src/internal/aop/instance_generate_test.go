package aop

import (
	"os"
	"strings"
	"testing"
)

func TestExactSkeleton(t *testing.T) {
	t.Chdir(bindingModule(t, "store.go", `package sample

type ID int

func Save[T comparable](x T) T { return x }

type Store[T any] struct{}

func (*Store[T]) Save(x T) T { return x }
func (Store[T]) Read() (x T) { return }
`))
	for _, tc := range []struct{ query, kind, binding, signature string }{
		{"Save[ID]", "around", ".Bind(Save[ID],", "p.Proceed()"},
		{"Store[int].Save", "point", ".Bind((*Store[int]).Save,", ".Receiver[*Store[int]](p)"},
		{"Store[[]int].Read", "around", ".Bind((Store[[]int]).Read,", "p.Proceed()"},
	} {
		got, err := Generate(".", tc.query, tc.kind, "", true)
		if err != nil || !strings.Contains(got, tc.binding) || !strings.Contains(got, tc.signature) {
			t.Errorf("%s: %s %v", tc.query, got, err)
		}
	}
	for _, query := range []string{"Save[", "Save[[]int]", "Store[T].Save", "Save[int](1)"} {
		if _, err := Generate(".", query, "before", "", true); err == nil {
			t.Errorf("accepted invalid target %s", query)
		}
	}
}

func TestGenerateAroundPoint(t *testing.T) {
	t.Chdir(bindingModule(t, "service.go", `package sample
import "context"
func Read[V any](ctx context.Context, key V) (V, error) { return key, nil }
func Write(next string) {}
`))
	for _, tc := range []struct{ target, body string }{
		{"Read", " error { return p.Proceed() }"},
		{"Write", " { p.Proceed() }"},
	} {
		got, err := Generate(".", tc.target, "around", "Trace", true)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{`"context"`, ".Context, p ", ".Point)" + tc.body, ".Around(Trace)"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: missing %q in %s", tc.target, want, got)
			}
		}
	}
}

func TestExactInspection(t *testing.T) {
	dir := bindingModule(t, "save.go", `package sample

import a "github.com/hyperf/hf/src/aop"

type ID = int

func Save[T any](x T) T { return x }
func retry(p a.Point)   { _ = p.Proceed() }

type Tag string

func audit(tag Tag) {}

var Policy = a.Annotate[Tag](a.Before(audit))
var _ = a.Bind(Save[int], a.Around(retry), Policy.With("save"))
var _ = a.Bind(Save[bool], a.Tag(Tag("silent")))
`)
	for _, tc := range []struct{ cmd, query, want string }{
		{"explain", "Save", "Save[int]"},
		{"explain", "Save[ID]", "retry"},
		{"usages", "retry", "Save[int]"},
		{"preview", "Save[int]", "retry("},
	} {
		got, err := InspectDir(dir, tc.cmd, ".", tc.query)
		if err != nil || !strings.Contains(got, tc.want) {
			t.Errorf("%s %s: %s %v", tc.cmd, tc.query, got, err)
		}
	}
	if _, err := InspectDir(dir, "explain", ".", "Save[string]"); err == nil {
		t.Error("reported unbound instance")
	}
	if _, err := InspectDir(dir, "preview", ".", "Save[bool]"); err == nil {
		t.Error("previewed metadata-only instance")
	}
	if err := Sync(dir, ".", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := Sync(dir, ".", "check", nil); err != nil {
		t.Fatal(err)
	}
}

func TestExactQueryTypeIdentity(t *testing.T) {
	t.Chdir(bindingModule(t, "box.go", `package sample

import (
	"context"
	a "github.com/hyperf/hf/src/aop"
	"time"
)

type Box[V any] struct{}

func (Box[T]) Read() {}

type Duration int
type Ctx = context.Context

func Save[T any](ctx context.Context, x T) {}
func local()                               {}
func external()                            {}

var _ = a.Bind(Box[time.Duration].Read, a.Before(external))
var _ = a.Bind(Box[Duration].Read, a.Before(local))
`))
	got, err := Inspect("explain", ".", "Box[Duration].Read")
	if err != nil || !strings.Contains(got, "local") || strings.Contains(got, "external") {
		t.Errorf("wrong instance: %s %v", got, err)
	}
	if _, err := Inspect("explain", ".", "Box[T].Read"); err == nil {
		t.Error("unexpected declaration match")
	}
	got, err = Generate(".", "Save[Ctx]", "before", "", true)
	if err != nil || !strings.Contains(got, "x Ctx") {
		t.Errorf("special parameter: %s %v", got, err)
	}
}

func TestInstanceImportAliases(t *testing.T) {
	t.Chdir(bindingModule(t, "save.go", `package sample
import "net/http"
type Request = http.Request
func Save[T any](x T) {}
type Box[T any] struct{}
func (*Box[T]) Read() {}
`))
	const bindings = `package sample
import (
	web "net/http"
	a "github.com/hyperf/hf/src/aop"
)
func audit() {}
var _ = a.Bind(Save[*web.Request], a.Before(audit))
var _ = a.Bind((*Box[[]web.Header]).Read, a.Before(audit))
`
	if err := os.WriteFile("bind.go", []byte(bindings), 0600); err != nil {
		t.Fatal(err)
	}
	uses, err := Inspect("usages", ".", "audit")
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"sample.Save[*web.Request]", "sample.Box[[]web.Header].Read"} {
		if !strings.Contains(uses, query) {
			t.Errorf("missing %s in %s", query, uses)
		}
		got, err := Generate(".", query, "before", "", true)
		if err != nil || !strings.Contains(got, `"net/http"`) {
			t.Errorf("generate %s: %s %v", query, got, err)
		}
	}
	for _, query := range []string{"Save[*http.Request]", "sample.Save[*web.Request]", "Save[*Request]", "Box[[]web.Header].Read"} {
		got, err := Inspect("explain", ".", query)
		if err != nil || !strings.Contains(got, "audit") {
			t.Errorf("explain %s: %s %v", query, got, err)
		}
	}
	if got, err := Inspect("preview", ".", "Save[*web.Request]"); err != nil || !strings.Contains(got, "audit(") {
		t.Errorf("preview: %s %v", got, err)
	}
	if _, err := Inspect("explain", ".", "Save[web.Header]"); err == nil {
		t.Fatal("reported unbound instance")
	}
	if _, err := Generate(".", "Save[web.Header]", "before", "", true); err != nil {
		t.Errorf("first binding: %v", err)
	}
}

func TestInstanceReceiverAlias(t *testing.T) {
	t.Chdir(bindingModule(t, "box.go", `package sample
import (
	web "net/http"
	u "net/url"
)
type Box[T any] struct{}
func (*Box[T]) Read() {}
type Client = Box[map[*web.Request]*u.URL]
`))
	const bindings = `package sample
import a "github.com/hyperf/hf/src/aop"
import "net/http"
type Request = http.Request
func audit() {}
var _ = a.Bind((*Client).Read, a.Before(audit))
`
	if err := os.WriteFile("bind.go", []byte(bindings), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Inspect("usages", ".", "audit")
	const query = "Box[map[*web.Request]*u.URL].Read"
	if err != nil || !strings.Contains(got, query) {
		t.Fatalf("receiver alias: %s %v", got, err)
	}
	if _, err := Inspect("explain", ".", query); err != nil {
		t.Fatal(err)
	}
}

func TestAmbiguousInstanceImport(t *testing.T) {
	t.Chdir(bindingModule(t, "html.go", `package sample
import (
	"html/template"
	a "github.com/hyperf/hf/src/aop"
)
func Save[T any]() {}
func audit() {}
var _ = a.Bind(Save[*template.Template], a.Before(audit))
`))
	const other = `package sample
import "text/template"
type Text = template.Template
`
	if err := os.WriteFile("text.go", []byte(other), 0600); err != nil {
		t.Fatal(err)
	}
	const query = "Save[*template.Template]"
	_, inspectErr := Inspect("explain", ".", query)
	_, genErr := Generate(".", query, "before", "", false)
	for _, err := range []error{inspectErr, genErr} {
		if err == nil || !strings.Contains(err.Error(), "ambiguous") {
			t.Errorf("want ambiguous import, got %v", err)
		}
	}
	if _, err := os.Stat("aop_hfAdvice_before_Save_hook.go"); !os.IsNotExist(err) {
		t.Error("wrote advice for ambiguous type")
	}

	// Unrelated packages may declare a function of the same name without
	// binding any of its instances. Their imports must not affect the query.
	if err := os.Mkdir("other", 0700); err != nil {
		t.Fatal(err)
	}
	const unrelated = `package sample
import (
	"html/template"
	a "github.com/hyperf/hf/src/aop"
)
type HTML = template.Template
func Save[T any]() {}
func log() {}
func Run() {}
var _ = a.Bind(Run, a.Before(log))
`
	if err := os.WriteFile("other/html.go", []byte(unrelated), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename("text.go", "other/text.go"); err != nil {
		t.Fatal(err)
	}
	if got, err := Inspect("explain", "./...", query); err != nil || !strings.Contains(got, "audit") {
		t.Errorf("multi-package query: %s %v", got, err)
	}
}
