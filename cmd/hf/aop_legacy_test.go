package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Updating the CLI does not update an application's bundled runtime. Its old
// markers still type-check, but an unrecognized Bind would silently do nothing.
func TestAOPLegacyBindings(t *testing.T) {
	root, hf := buildAOPCLI(t, "hf")
	dir := t.TempDir()
	app := filepath.Join(dir, "app")
	runCmd(t, root, hf, "new", "--preset", "minimal", app, "example.org/demo")
	legacy := filepath.Join(app, "framework", "aop")
	if err := os.Rename(legacy, filepath.Join(dir, "current")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(legacy, 0755); err != nil {
		t.Fatal(err)
	}
	// Minimal pre-Weave API, with no aop/runtime package.
	writeTestFile(t, legacy, "bind.go", `package aop
import "context"
type Next func(context.Context) error
type Binding struct{}
type Hook struct{}
type AnnotationSpec[A any] struct{}
func Bind[T any](target T, hooks ...Hook) Binding { return Binding{} }
func BindWithContext[T any](target T, hooks ...Hook) Binding { return Binding{} }
func Before[F any](fn F, priority ...int) Hook { return Hook{} }
func Annotate[A any](hooks ...Hook) AnnotationSpec[A] { return AnnotationSpec[A]{} }
func Match(patterns ...string) Binding { return Binding{} }
func Require(binding Binding) Binding { panic("not woven") }
`)
	users := filepath.Join(app, "users")
	if err := os.Mkdir(users, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, app, "binding.go", "package main\nimport _ \"example.org/demo/users\"\n")
	writeTestFile(t, users, "users.go", `package users
import ("strings"; "github.com/hyperf/hf/aop")
func Trim(name *string) { *name = strings.TrimSpace(*name) }
func Normalize(name string) string { return name }
var _ = aop.Bind(Normalize, aop.Before(Trim, 20))
`)
	const hint = "upgrade the HF runtime"
	for _, args := range [][]string{
		{"aop", "check", "--strict", "--json", "./users"},
		{"go", "build", "./users"},
		{"test", "-count=1", "./users"},
		{"build", "."},
	} {
		runCmdFail(t, app, hf, hint, args...)
	}

	for _, tc := range []struct{ imports, rule, marker string }{
		{`old "github.com/hyperf/hf/aop"`, `var _ = old.BindWithContext(Work, old.Before(Work))`, "BindWithContext"},
		{`. "github.com/hyperf/hf/aop"`, `var note = Annotate[Note](Before(Work))`, "Annotate"},
		{`a "\x67ithub.com/hyperf/hf/aop"`, `var _ = a.Bind(Work, a.Before(Work))`, "Bind"},
		{`a "github.com/hyperf/hf/aop"`, `var _ = a.Require(a.Bind(a.Match("Work"), a.Before(Work)))`, "Require"},
		{`a "github.com/hyperf/hf/aop"`, `var _ = a.Match("Work")`, "Match"},
	} {
		writeTestFile(t, users, "users.go", "package users\nimport "+tc.imports+"\ntype Note struct{}\nfunc Work(){}\n"+tc.rule+"\n")
		runCmdFail(t, app, hf, "legacy aop."+tc.marker, "aop", "check", "--strict", "./users")
	}

	// Neither a real import for a type nor unrelated Bind calls are rules.
	other := filepath.Join(app, "other")
	if err := os.Mkdir(other, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, other, "other.go", "package other\nfunc Bind() int { return 1 }\n")
	writeTestFile(t, users, "users.go", `package users
import ("example.org/demo/other"; "github.com/hyperf/hf/aop")
var next aop.Next
var _ = other.Bind()
func local(aop interface{ Bind() }) { aop.Bind() }
`)
	runCmd(t, app, hf, "aop", "check", "--strict", "./users")
	runCmd(t, app, hf, "go", "build", "./users")
}
