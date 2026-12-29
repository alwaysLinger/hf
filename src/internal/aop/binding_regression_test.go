package aop

import (
	"fmt"
	"go/build"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func bindingModule(t *testing.T, filename, code string) string {
	t.Helper()
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	mod := fmt.Sprintf("module sample\ngo 1.26.0\nrequire github.com/hyperf/hf v0.0.0\nreplace github.com/hyperf/hf => %q\n", filepath.ToSlash(root))
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filename), []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestMetadataOnlyTag(t *testing.T) {
	const src = `package sample
import a "github.com/hyperf/hf/src/aop"
type Label string
func Read(){}
var _ = a.Bind(Read, a.Tag(Label("query")))
`
	dir := bindingModule(t, "a.go", src)
	args := []string{"-importcfg", importConfig(t), filepath.Join(dir, "a.go")}
	if err := Compile("sample", dir, args, func(got []string) error {
		if !slices.Equal(got, args) {
			t.Fatalf("unexpected compiler inputs %v", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for cmd, query := range map[string]string{"explain": "Read", "usages": "Label"} {
		out, err := InspectDir(dir, cmd, ".", query)
		if err != nil || !strings.Contains(out, "sample.Read") || !strings.Contains(out, "annotation=sample.Label") {
			t.Fatalf("%s: %s %v", cmd, out, err)
		}
		if cmd == "explain" && !strings.Contains(out, "metadata only") {
			t.Fatalf("missing metadata-only explanation: %s", out)
		}
	}
	if _, err := InspectDir(dir, "preview", ".", "Read"); err == nil || !strings.Contains(err.Error(), "no woven target") {
		t.Fatalf("preview of metadata-only target: %v", err)
	}
	if err := Sync(dir, ".", "check", nil); err != nil {
		t.Fatal(err)
	}
	// Metadata-only declarations must not shift generated helper names.
	if err := os.WriteFile(filepath.Join(dir, "b.go"), []byte("package sample\nfunc Log(){}\n//hyperf:before Log\nfunc Write(){}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := InspectDir(dir, "preview", ".", "Write")
	if err != nil || !strings.Contains(out, "func Write(") || !strings.Contains(out, "hf_body0") {
		t.Fatalf("preview of woven target: %s %v", out, err)
	}
}

func TestAnnotationOverridesRetainBindingRules(t *testing.T) {
	cfg := importConfig(t)
	const src = `package sample
import a "github.com/hyperf/hf/src/aop"
type Role string
func Log(r Role){}
func Run(){}
var Spec = a.Annotate[Role](a.Before(Log))
`
	for _, tc := range []struct{ batch, explicit, want string }{
		{`a.BindWithContext(a.Match("Run"), Spec.With("default"))`, `a.Bind(Run, Spec.With("explicit"))`, "BindWithContext requires"},
		{`a.Bind(a.Match("Run"), Spec.With("default"))`, `a.Bind(Run, a.Tag(Role("explicit")))`, "Tag cannot override"},
		{`a.Require(a.Bind(a.Match("Run"), Spec.With("default")))`, `a.Bind(Run, Spec.With("explicit"))`, "cannot override a required annotation"},
	} {
		batch := "var _ = " + tc.batch + "\n"
		explicit := "var _ = " + tc.explicit + "\n"
		badSource(t, cfg, src+batch+explicit, tc.want)
		badSource(t, cfg, src+explicit+batch, tc.want)
	}
	const batch = "var _ = a.Bind(a.Match(\"Run\"), Spec.With(\"default\"))\n"
	const explicit = "var _ = a.Bind(Run, Spec.With(\"explicit\"))\n"
	badSource(t, cfg, src+batch+explicit+batch, "duplicate annotation")
	badSource(t, cfg, src+explicit+batch+explicit, "duplicate annotation")
}

func TestGenerateBuildConstraints(t *testing.T) {
	name := "read_" + runtime.GOOS + "_" + runtime.GOARCH + ".go"
	dir := bindingModule(t, name, "//go:build feature || alternate\n\npackage sample\nfunc Read(){}\n")
	t.Chdir(dir)
	t.Setenv("GOFLAGS", "-tags=feature")
	dry, err := Generate(".", "Read", "before", "Log", true)
	if err != nil {
		t.Fatal(err)
	}
	path, err := Generate(".", "Read", "before", "Log", false)
	if err != nil {
		t.Fatal(err)
	}
	path = strings.TrimSpace(path)
	if data, err := os.ReadFile(path); err != nil || string(data) != dry {
		t.Fatalf("generated advice differs from dry run: %s %v", data, err)
	}
	for _, tc := range []struct{ os, arch, tag string }{
		{runtime.GOOS, runtime.GOARCH, "feature"},
		{runtime.GOOS, runtime.GOARCH, "alternate"},
		{runtime.GOOS, runtime.GOARCH, "other"},
		{"other", runtime.GOARCH, "feature"},
		{runtime.GOOS, "other", "alternate"},
	} {
		ctx := build.Context{GOOS: tc.os, GOARCH: tc.arch, BuildTags: []string{tc.tag}}
		want, err := ctx.MatchFile(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := ctx.MatchFile(dir, filepath.Base(path)); err != nil || got != want {
			t.Fatalf("%+v: generated file matches %v, want %v, err %v", tc, got, want, err)
		}
	}
}

func TestAnnotatedAdviceOrder(t *testing.T) {
	cfg := importConfig(t)
	const code = `package sample
import a "github.com/hyperf/hf/src/aop"
type Role string
func Record(r Role){}
var Spec=a.Annotate[Role](a.Before(Record))
var _=a.Bind(Run,a.Before(Log))
var _=a.Bind(Log,Spec.With("role"))
`
	for _, decls := range []string{"func Run(){}; func Log(){}", "func Log(){}; func Run(){}"} {
		badSource(t, cfg, code+decls, "cannot use woven function as advice")
	}
}

func TestGroupedProvidersPreserveOrder(t *testing.T) {
	runWoven(t, `package main
var order string
func record(s string) func() string {
	order += s
	return func() string { return s }
}
// Parameters deliberately reverse the order of the two providers.
func logPair(y, x string) { order += x+y }
func read() {}
func main() {
	if order != "abcd" { panic(order) }
	read()
	if order != "abcdbc" { panic(order) }
}
`, `package main
import a "github.com/hyperf/hf/src/aop"
var (
	_ = record("a")
	_ = a.Require(a.Bind(read, a.Before(logPair).WithFunc("x", record("b")).WithFunc("y", record("c"))))
	_ = record("d")
)
`)
}
