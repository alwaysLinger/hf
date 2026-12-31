package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hyperf/hf"
)

func TestAOPDirectiveCoexistence(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOPROXY", "off")

	setup := func(t *testing.T, code string) string {
		t.Helper()
		root := filepath.Join(t.TempDir(), "app")
		if err := hf.CreateProject(root, "example.org/app", hf.ProjectOptions{Preset: "minimal"}); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(root, "modules", "demo")
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "demo.go"), []byte(code), 0644); err != nil {
			t.Fatal(err)
		}
		return root
	}

	t.Run("coexists with provide route and command", func(t *testing.T) {
		root := setup(t, `package demo

import (
	"context"
	"net/http"

	"github.com/hyperf/hf/web"
)

type Service struct{}

type Public struct{}

//hyperf:aop:generated:begin
//hyperf:unknown ignored
//hyperf:before ignored
//hyperf:aop:generated:end


//hyperf:provide
//hyperf:annotation Public
func NewService() *Service { return &Service{} }

//hyperf:annotation Public
func (s *Service) helper(v string) string { return v }

//hyperf:route GET /demo
//hyperf:annotation Public
func Handle(r *http.Request, s *Service) (web.Response, error) {
	return web.Text(http.StatusOK, s.helper("ok")), nil
}

//hyperf:command demo run
//hyperf:annotation Public
func Run(ctx context.Context, args []string, s *Service) (string, error) {
	return s.helper("ok"), nil
}
`)
		plan, err := Generate(root, false)
		if err != nil {
			t.Fatalf("expected valid coexistence, got: %v", err)
		}
		var foundRoute, foundCmd, foundProvide bool
		for _, e := range plan.Entries {
			switch e.Symbol {
			case "example.org/app/modules/demo.Handle":
				foundRoute = e.Kind == "route"
			case "example.org/app/modules/demo.Run":
				foundCmd = e.Kind == "command"
			case "example.org/app/modules/demo.NewService":
				foundProvide = e.Kind == "provide"
			}
		}
		if !foundRoute || !foundCmd || !foundProvide {
			t.Fatalf("missing entries: route=%v cmd=%v provide=%v", foundRoute, foundCmd, foundProvide)
		}
	})

	for _, kind := range []string{"before", "after", "aspect", "repeat"} {
		t.Run("migrate "+kind, func(t *testing.T) {
			root := setup(t, "package demo\n//hyperf:"+kind+" Trace\nfunc Foo() {}\n")
			_, err := Generate(root, false)
			if err == nil || !strings.Contains(err.Error(), "//hyperf:"+kind) || !strings.Contains(err.Error(), "aop.Weave") {
				t.Fatalf("expected a migration hint for %s, got %v", kind, err)
			}
		})
	}

	for _, tc := range []struct{ name, code, want string }{
		{"type", "//hyperf:annotation Public\ntype S struct{}", "annotation"},
		{"var", "//hyperf:annotation Public\nvar V int", "annotation"},
		{"detached", "//hyperf:annotation Public\n\nfunc Foo() {}", "unattached directive"},
		{"typo", "//hyperf:beforeFoo Trace\nfunc Foo() {}", "beforeFoo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := setup(t, "package demo\n"+tc.code+"\n")
			_, err := Generate(root, false)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}
