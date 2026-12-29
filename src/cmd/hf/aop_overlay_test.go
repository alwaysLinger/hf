package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAOPExternalBindings(t *testing.T) {
	if testing.Short() {
		t.Skip("requires child Go builds")
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOPROXY", "off")
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin, app := filepath.Join(dir, "hf.exe"), filepath.Join(dir, "my app")
	runCmd(t, root, "go", "build", "-o", bin, "./src/cmd/hf")
	runCmd(t, dir, bin, "new", "--preset", "minimal", app, "example.org/app")
	componentPlanProxy(t, dir)
	runCmd(t, app, "go", "mod", "edit", "-require=example.org/addons@v1.2.3")
	runCmd(t, app, "go", "mod", "download", "example.org/addons")
	mkdir := func(name string) string {
		t.Helper()
		path := filepath.Join(app, name)
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	writeTestFile(t, app, "main.go", `package main
import ("example.org/addons/shared"; "example.org/app/local")
func main(){ println(len(shared.ConfigProvider()),local.Run(2)) }
`)
	writeTestFile(t, mkdir("local"), "local.go", `package local
func Run(n int) int {return hidden(n)}
func hidden(n int) int {return n}
`)
	writeTestFile(t, mkdir("advice"), "policy.go", `package advice
import ("context"; "github.com/hyperf/hf/src/aop")
func Double(n *int){ *n *= 2 }
func Wrap(ctx context.Context, p aop.Point) {
	if ctx == nil { panic("missing fallback context") }
	p.Proceed()
	if v, ok := aop.Value[map[string]any](p); !ok || v != nil { panic("unexpected original value") }
	aop.SetValue(p, map[string]any{"ok": true})
}
`)
	writeTestFile(t, mkdir(".hf/aop/example.org/app/local"), "bind.go", `package local
import ("github.com/hyperf/hf/src/aop"; "example.org/app/advice")
var _=aop.Require(aop.Bind(hidden,aop.Before(advice.Double)))
`)
	target := mkdir(".hf/aop/example.org/addons/shared")
	const binding = `package shared
import ("github.com/hyperf/hf/src/aop"; "example.org/app/advice")
var _=aop.Require(aop.Bind(ConfigProvider,aop.Around(advice.Wrap)))
`
	writeTestFile(t, target, "bind.go", binding)
	want := func(output, expected string) {
		t.Helper()
		if got := strings.TrimSpace(output); got != expected {
			t.Fatalf("got %q want %q", got, expected)
		}
	}
	want(runCmd(t, app, "go", "run", "."), "0 2")
	runCmd(t, app, bin, "generate", ".")
	runCmd(t, app, bin, "check", ".")
	out := runCmd(t, app, bin, "aop", "explain", "example.org/addons/shared", "ConfigProvider")
	if !strings.Contains(out, "advice.Wrap") || !strings.Contains(out, ".hf/aop/example.org/addons/shared/bind.go") {
		t.Fatal(out)
	}
	want(runCmd(t, app, bin, "go", "run", "."), "1 4")
	want(runCmd(t, app, bin, "run", "probe"), "1 4")
	runCmd(t, app, bin, "build", ".")
	want(runCmd(t, app, filepath.Join(app, "dist", "app")), "1 4")
	runCmd(t, app, bin, "aop", "sync", "./local")
	data, err := os.ReadFile(filepath.Join(app, "local/local.go"))
	if err != nil || !strings.Contains(string(data), "Woven order: advice.Double") {
		t.Fatalf("%s %v", data, err)
	}
	writeTestFile(t, app, "main_test.go", `package main
import ("testing"; "example.org/addons/shared"; "example.org/app/local")
func TestWoven(t *testing.T){ if len(shared.ConfigProvider())!=1 || local.Run(2)!=4 { t.Fatal("missing advice") } }
`)
	runCmd(t, app, bin, "test", "-cover", "-count=1", "./...")
	writeTestFile(t, target, "bind.go", "//go:build enabled\n\n"+binding)
	want(runCmd(t, app, bin, "go", "run", "."), "0 4")
	want(runCmd(t, app, bin, "go", "run", "-tags=enabled", "."), "1 4")
	writeTestFile(t, target, "bind.go", strings.Replace(binding, "ConfigProvider", "Missing", 1))
	runCmdFail(t, app, bin, "Missing", "go", "build", ".")
	runCmd(t, app, "go", "mod", "verify")
	want(runCmd(t, app, "go", "run", "."), "0 2")

	// Move the local package into a legacy dependency. Its own declarations
	// stay inactive, even when the consumer opts in to a different binding.
	writeTestFile(t, target, "bind.go", binding)
	runCmd(t, app, "go", "mod", "edit", "-require=example.org/app/local@v0.0.0", "-replace=example.org/app/local=./local")
	writeTestFile(t, app, "local/go.mod", "module example.org/app/local\ngo 1.17\n")
	writeTestFile(t, app, "local/local.go", `package local
func inc(n *int){ *n++ }
//hyperf:before inc
func Run(n int)int{return n}
`)
	writeTestFile(t, app, ".hf/aop/example.org/app/local/bind.go", `//go:build go1.26 && enabled

package local
import "github.com/hyperf/hf/src/aop"
type Factor int
func scale(n *int, f Factor){ *n *= int(f) }
var policy = aop.Annotate[Factor](aop.Before(scale))
var _ = aop.Bind(Run, policy.With(2))
`)
	want(runCmd(t, app, bin, "go", "run", "."), "1 2")
	want(runCmd(t, app, bin, "go", "run", "-tags=enabled", "."), "1 4")
	t.Setenv("GOFLAGS", "-tags=enabled")
	if out := runCmd(t, app, bin, "aop", "preview", "example.org/app/local", "Run"); !strings.Contains(out, "hf_annotation(policy.With, 2)") {
		t.Fatal(out)
	}
}

func TestAOPInvocationContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("requires a woven test binary")
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	app := t.TempDir()
	bin := filepath.Join(app, "hf.exe")
	runCmd(t, root, "go", "build", "-o", bin, "./src/cmd/hf")
	runCmd(t, app, "go", "mod", "init", "example.org/contracts")
	runCmd(t, app, "go", "mod", "edit", "-require=github.com/hyperf/hf@v0.0.0", "-replace=github.com/hyperf/hf="+root)
	writeTestFile(t, app, "contract_test.go", `package contracts
import ("testing";"errors";a "github.com/hyperf/hf/src/aop")

type Role string
var seen Role
func record(r Role) { seen=r }
var policy = a.Annotate[Role](a.Before(record))
func explicit() {}
var _ = a.Bind(a.Match("explicit"),policy.With("default"))
var _ = a.Bind(explicit,policy.With("explicit"))

func tagged() (int,error) {return 1,nil}
func tag(p a.Point)error{
	v,ok:=a.Annotation[Role](p)
	if !ok || v!="tag" {return a.ErrBinding}
	return p.Proceed()
}
var _=a.Bind(tagged,a.Tag[Role]("tag"),a.Around(tag))

func replace(p a.Point) error { return a.SetValue(p, 7) }
func short()(int,error){panic("called after short circuit")}
var _=a.Bind(short,a.Around(replace))

func direct()(int,error){panic("guard bypassed")}
func wrapped()(int,error){panic("guard bypassed")}
func deny()error{return errors.New("denied")}
func passthrough(p a.Point) error {return p.Proceed()}
func recoverError(p a.Point)error{_ = p.Proceed(); return a.ClearError(p)}
var _=a.Bind(direct,a.Around(recoverError),a.Before(deny))
var _=a.Bind(wrapped,a.Around(recoverError),a.Around(passthrough),a.Before(deny))

func TestContract(t *testing.T){
	explicit()
	if seen!="explicit"{t.Fatal(seen)}
	if v,err:=tagged();v!=1||err!=nil{t.Fatal(v,err)}
	if v,err:=short();v!=7||err!=nil{t.Fatal(v,err)}
	if _,err:=direct();!errors.Is(err,a.ErrMissingResult){t.Fatal(err)}
	if _,err:=wrapped();!errors.Is(err,a.ErrMissingResult){t.Fatal(err)}
}
`)
	runCmd(t, app, bin, "test", "-count=1", ".")

	// A method value could outlive the advice. Reject the capture before running the target.
	writeTestFile(t, app, "retain_test.go", `package contracts
import a "github.com/hyperf/hf/src/aop"
var saved func() error
func retain(p a.Point) { saved = p.Proceed }
var _ = a.Bind(short, a.Around(retain))
`)
	runCmdFail(t, app, bin, "direct synchronous call", "test", "-count=1", ".")
}
