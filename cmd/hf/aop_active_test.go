package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAOPActiveApplicationSources(t *testing.T) {
	root, hf := buildAOPCLI(t, "hf")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(dir, "demo")
	runCmd(t, root, hf, "new", "--preset", "minimal", app, "example.org/demo")
	t.Setenv("HF_ENV", "local")
	modules := filepath.Join(app, "modules")
	probe := filepath.Join(modules, "probe")
	external := filepath.Join(dir, "probe")
	nested := filepath.Join(app, "plug")
	for _, d := range []string{probe, external, nested} {
		if err := os.Mkdir(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, dep := range []struct{ dir, path, replace string }{
		{external, "example.org/probe", "../probe"},
		{nested, "example.org/demo/plug", "./plug"},
	} {
		writeTestFile(t, dep.dir, "go.mod", "module "+dep.path+"\n\ngo 1.26.0\nrequire github.com/hyperf/hf v0.0.0\n")
		runCmd(t, app, "go", "mod", "edit", "-require="+dep.path+"@v0.0.0", "-replace="+dep.path+"="+dep.replace)
	}

	writeTestFile(t, dir, "go.work", "go 1.26.0\nuse (\n ./demo\n ./demo/framework\n ./demo/plug\n ./probe\n)\n")

	const body = `package probe
import "context"
%s
func ConfigProvider() map[string]any { return map[string]any{} }
func normalize(_ context.Context, p a.Point) error { a.SetArg(p, "value", "normalized"); return p.Proceed() }
%s
func Format(value string) string { return value }
//hyperf:command probe format
func Run(context.Context, []string) (string,error) { return Format("raw"),nil }
`
	const bind = "a.Weave(Format, a.WithAspect(a.Func(normalize)))"
	const imports = `import a "github.com/hyperf/hf/aop"`
	const required = "var _ = a.Require(" + bind + ")"
	output := func(t *testing.T, want string) {
		t.Helper()
		log := runCmd(t, app, hf, "build", "--force", ".")
		if want == "raw" && !strings.Contains(log, "cannot be woven") {
			t.Fatal(log)
		}
		if got := runCmd(t, app, "./dist/app", "probe", "format"); strings.TrimSpace(got) != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}

	for _, dep := range []struct{ dir, path string }{
		{external, "example.org/probe"},
		{nested, "example.org/demo/plug"},
	} {
		t.Run(dep.path, func(t *testing.T) {
			writeTestFile(t, probe, "probe.go", fmt.Sprintf("package probe\n//hyperf:component\nimport _ %q\n", dep.path))
			writeTestFile(t, dep.dir, "probe.go", fmt.Sprintf(body, imports, "var _ = "+bind))
			if log := runCmdStderr(t, app, hf, "generate"); !strings.Contains(log, dep.path+".Format") {
				t.Fatal(log)
			}
			warning := runCmd(t, app, hf, "aop", "check", "--json")
			if !strings.Contains(warning, `"level":"warning"`) || !strings.Contains(warning, dep.path+".Format") || !strings.Contains(warning, "Move") {
				t.Fatal(warning)
			}
			runCmdFail(t, app, hf, "dependency_binding", "aop", "check", "--strict")
			runCmdFail(t, probe, hf, dep.path+".Format", "aop", "check", "--strict", ".")
			output(t, "raw")

			writeTestFile(t, dep.dir, "probe.go", fmt.Sprintf(body, imports, required))
			for _, args := range [][]string{{"generate"}, {"aop", "check", "--strict"}, {"build", "--force"}} {
				runCmdFail(t, app, hf, dep.path+".Format", args...)
			}
			// A go.work use directive also makes the dependency a main module.
			// The launcher still owns only the application.
			t.Setenv("GOWORK", filepath.Join(dir, "go.work"))
			runCmdFail(t, app, hf, dep.path+".Format", "build", "--force")
			if got := runCmd(t, app, "./dist/app", "probe", "format"); strings.TrimSpace(got) != "raw" {
				t.Fatalf("failed delivery replaced the previous executable: %s", got)
			}
		})
	}

	checkLocal := func(t *testing.T, code string, mandatory bool) {
		t.Helper()
		writeTestFile(t, probe, "probe.go", code)
		runCmd(t, app, hf, "generate")
		if mandatory {
			runCmd(t, app, hf, "aop", "check", "--strict")
		} else {
			runCmdFail(t, app, hf, "optional_binding", "aop", "check", "--strict")
		}
		output(t, "normalized")
	}
	checkLocal(t, fmt.Sprintf(body, imports, "var _ = "+bind), false)
	checkLocal(t, fmt.Sprintf(body, imports, required), true)
	writeTestFile(t, external, "probe.go", `package probe
import (
	"context"
	a "github.com/hyperf/hf/aop"
)
func Normalize(_ context.Context, p a.Point) error { a.SetArg(p, "value", "normalized"); return p.Proceed() }`)
	checkLocal(t, fmt.Sprintf(body, imports+"\n"+`import policy "example.org/probe"`, strings.Replace(required, "normalize", "policy.Normalize", 1)), true)
	for _, extra := range []string{"", "func WeaveBook() {}"} {
		checkLocal(t, fmt.Sprintf(body, imports+"\ntype Mark struct{}\nvar _ = a.OnAnnotation[Mark](a.Func(normalize))\nconst Hint = \"//hyperf:weave\"", extra+"\n//hyperf:annotation Mark"), false)
	}
}

func TestAOPActiveCgoCommands(t *testing.T) {
	root, hf := buildAOPCLI(t, "hf")
	if strings.TrimSpace(runCmd(t, root, "go", "env", "CGO_ENABLED")) != "1" {
		t.Skip("cgo disabled")
	}
	app := filepath.Join(t.TempDir(), "demo")
	runCmd(t, root, hf, "new", "--preset", "minimal", app, "example.org/demo")
	writeTestFile(t, filepath.Join(app, "modules", "app"), "feature.go", `//go:build feature

package app
import "C"
import "context"

//hyperf: command addon
func Addon(context.Context, []string) (string,error) { return "active",nil }
`)
	for _, tc := range []struct {
		flags, cgo string
		active     bool
	}{
		{"-tags=feature", "1", true},
		{"", "1", false},
		{"-tags=feature", "0", false},
	} {
		t.Setenv("GOFLAGS", tc.flags)
		t.Setenv("CGO_ENABLED", tc.cgo)
		runCmd(t, app, hf, "generate")
		runCmd(t, app, hf, "aop", "check", "--strict")
		manifest, err := os.ReadFile(filepath.Join(app, "wired", "manifest.json"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(manifest), "example.org/demo/modules/app.Addon") != tc.active {
			t.Fatalf("GOFLAGS=%q CGO_ENABLED=%s: %s", tc.flags, tc.cgo, manifest)
		}
		runCmd(t, app, hf, "build", "--force")
		if !tc.active {
			runCmdFail(t, app, "./dist/app", "unknown command", "addon")
		} else if got := runCmd(t, app, "./dist/app", "addon"); strings.TrimSpace(got) != "active" {
			t.Fatal(got)
		}
	}
}
