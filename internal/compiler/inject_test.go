package compiler

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Separate modules force the emitter to respect the plugin's public alias.
// Importing the underlying internal package would break at go build.
func TestM20Injection(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	root := t.TempDir()
	framework, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	write := func(file, body string) {
		t.Helper()
		path := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, "wired", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	write("go.mod", fmt.Sprintf(`module example.org/host

go 1.26.0

require (
 github.com/hyperf/hf v0.0.0
 example.org/plugin v0.0.0
)
replace github.com/hyperf/hf => %q
replace example.org/plugin => ./plugin
`, framework))
	write("plugin/go.mod", "module example.org/plugin\n\ngo 1.26.0\n")
	write("plugin/internal/api/store.go", "package api\ntype Store interface{ Number()int }\n")
	const plugin = `package plugin
import (
 "errors"
 "example.org/plugin/internal/api"
)
type Store = api.Store
func ConfigProvider() map[string]any{return nil}

var Opened int
var Released []int
var FailAt int

type Connection struct{ Id int }
func (c *Connection)Number()int{return c.Id}

//hyperf:inject
type View struct{
 Service Store "hf:\"inject\""
 Concrete *Connection "json:\"-\" hf:\"inject\""
}

//hyperf:bind Store separate
func NewConnection()(*Connection,func()error,error){
 Opened++
 n:=Opened
 close:=func()error{Released=append(Released,n);return nil}
 if n==FailAt{return nil,close,errors.New("partial resource")}
 return &Connection{n},close,nil
}
`
	write("plugin/provider.go", plugin)
	write("modules/host/load.go", `package host
//hyperf:component
import _ "example.org/plugin"
`)
	const host = `package host
import (
 "context"
 "errors"
 "strconv"
 "example.org/plugin"
 "github.com/hyperf/hf/di"
)
type Job struct{ Store plugin.Store }
func NewJob(s plugin.Store)*Job{return &Job{s}}
type ByPriority interface{ Number()int }
type Backup struct{}
func (*Backup)Number()int{return -1}

//hyperf:provide 100
func NewBackup()*Backup{return &Backup{}}

type Cache struct{ Store plugin.Store }
var Caches int

//hyperf:provide lazy
func NewCache(s plugin.Store)*Cache{Caches++;return &Cache{s}}

type Request struct{ Number int; Store plugin.Store }
var Calls,Releases int

//hyperf:provide scoped
func NewRequest(ctx context.Context,s plugin.Store)(*Request,func()error,error){
 Calls++
 return &Request{Calls,s},func()error{Releases++;return nil},nil
}

//hyperf:inject
type Handler struct{
 View *plugin.View "hf:\"inject\""
 Job *Job "hf:\"inject\""
 Scope *di.Scoped[*Request] "hf:\"inject\""
 Cache *di.Lazy[*Cache] "hf:\"inject\""
 ViaPriority ByPriority "hf:\"inject\""
 Ignored *Request
}

//hyperf:command check
func Check(ctx context.Context,args []string,h *Handler,s plugin.Store,c *plugin.Connection,r *Request)(string,error){
 local,err:=h.Scope.Get(ctx)
 if err!=nil{return "",err}
 cache,err:=h.Cache.Get()
 if err!=nil{return "",err}
 if Caches!=1 || cache.Store!=s || h.ViaPriority.Number()!=-1{return "",errors.New("lazy or priority")}
 if r!=local || r.Store!=s || h.Job.Store!=s || s!=h.View.Service || c!=h.View.Concrete || h.Ignored!=nil {
  return "",errors.New("wrong key or lifetime")
 }
 return strconv.Itoa(r.Number),nil
}
`
	write("modules/host/app.go", host)
	write("wired/generated_test.go", `package wired
import (
 "testing"
 "os"
 "slices"
 "example.org/plugin"
 "example.org/host/modules/host"
 "github.com/hyperf/hf/di"
)
func TestAssembly(t *testing.T){
 separate:=os.Getenv("SEPARATE")=="true"
 releases:=[]int{1}
 if separate{
  releases=[]int{2,1}
  plugin.FailAt=2
  bad,err:=Build()
  if err==nil||bad!=nil||!slices.Equal(plugin.Released,releases){t.Fatal("failed build",bad,err,plugin.Released)}
  plugin.Opened,plugin.Released,plugin.FailAt=0,nil,0
 }
 app,err:=Build()
 if err!=nil{t.Fatal(err)}
 h,err:=di.Get[*host.Handler](app.Container)
 if err!=nil{t.Fatal(err)}
 raw,err:=di.Get[plugin.Store](app.Container)
 if err!=nil||raw!=h.View.Service||raw.Number()!=len(releases)||h.View.Concrete.Id!=1||plugin.Opened!=len(releases)||host.Caches!=0{t.Fatal("binding identity",err,h.View,raw)}
 for _,expected:=range []string{"1","2"}{
  got,err:=app.Call(t.Context(),"check")
  if err!=nil||got!=expected||host.Releases!=host.Calls{t.Fatal("scope",got,expected,err,host.Releases)}
 }
 if app.Close()!=nil||app.Close()!=nil||!slices.Equal(plugin.Released,releases){t.Fatal("close",plugin.Released)}
}
`)
	for _, separate := range []bool{false, true} {
		if !separate {
			write("plugin/provider.go", strings.Replace(plugin, "Store separate", "Store", 1))
		} else {
			write("plugin/provider.go", plugin)
		}
		plan, err := Generate(root, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = Generate(root, true); err != nil {
			t.Fatal(err)
		}
		report, err := plan.Explain("check")
		if err != nil || !strings.Contains(report, "Service: example.org/plugin/internal/api.Store") || strings.Contains(report, "(separate)") != separate {
			t.Fatal(err, report)
		}
		if _, err = plan.Explain("example.org/plugin.Store"); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(read("manifest.json"), []byte(`"separate": true`)) != separate || bytes.Contains(read("zz_hyperf.gen.go"), []byte("di.BindSeparate[")) != separate {
			t.Fatal("wrong output binding mode")
		}
		first, last := slices.Index(plan.Construction, "example.org/plugin.NewConnection"), slices.Index(plan.Construction, "example.org/plugin.View")
		if first < 0 || first >= last {
			t.Fatal("field construction order", plan.Construction)
		}
		cmd := exec.Command("go", "test", "-count=1", "-race", "./wired")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), fmt.Sprintf("SEPARATE=%t", separate))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("separate %t: %v\n%s", separate, err, out)
		}
	}
	t.Log("M20 DI: 2 binding modes, external alias, injected fields, scoped requests and reverse release passed")
	manifest, code := read("manifest.json"), read("zz_hyperf.gen.go")
	for _, tc := range []struct{ extra, reason string }{
		{"\n//hyperf:inject\ntype Loop struct{ Self *Loop `hf:\"inject\"` }", "dependency cycle"},
		{`
type Left struct{}
type Right struct{}
func NewLeft(r *Right) *Left { return nil }
func NewRight(l *Left) *Right { return nil }
`, "dependency cycle example.org/host/modules/host.NewLeft -> example.org/host/modules/host.NewRight -> example.org/host/modules/host.NewLeft"},
		{"\nfunc NewHandler()*Handler{return nil}", "duplicate binding"},
		{"\n//hyperf:inject\ntype Unsafe struct{ R *Request `hf:\"inject\"` }", "Unsafe.R: cannot capture scoped"},
		{"\n//hyperf:inject\ntype Bad struct{ C *int `hf:\"inject\"` }", "Bad.C: missing binding"},
		{`
type Alternative interface{ X() }
type A struct{}
type B struct{}
func (*A)X(){}
func (*B)X(){}
func NewA()*A{return &A{}}
func NewB()*B{return &B{}}
//hyperf:inject
type Twin struct{ F Alternative "hf:\"inject\"" }
`, "Twin.F: ambiguous"},
	} {
		write("modules/host/app.go", host+tc.extra+"\n")
		_, err := Generate(root, false)
		if err == nil || !strings.Contains(err.Error(), tc.reason) || !strings.Contains(err.Error(), "modules/host/app.go:") {
			t.Fatalf("expected %q, got %v", tc.reason, err)
		}
		if !bytes.Equal(read("manifest.json"), manifest) || !bytes.Equal(read("zz_hyperf.gen.go"), code) {
			t.Fatal("failed generation replaced previous output")
		}
	}
	t.Log("M20 DI: cycle, duplicate, scoped capture, missing dependency and ambiguity rejected without replacing output")
}

func TestM20InjectionDiagnostics(t *testing.T) {
	for _, tc := range []struct{ fields, reason string }{
		{"N *int", "at least one field"},
		{"a *int `hf:\"inject\"`", "exported"},
		{"*int `hf:\"inject\"`", "exported"},
		{"I int `hf:\"inject\"`", "pointer or interface"},
		{"I any `hf:\"inject\"`", "empty interface"},
		{"N *int `hf:\"missing\"`", "exactly one"},
		{"N *int `hf:\"inject\" hf:\"inject\"`", "exactly one"},
		{"N *int `hf:inject`", "invalid struct tag"},
	} {
		fs := token.NewFileSet()
		f, err := parser.ParseFile(fs, "declaration.go", "package example\ntype Service struct{"+tc.fields+"}", 0)
		if err != nil {
			t.Fatal(err)
		}
		pkg, err := new(types.Config).Check("example.org/example", fs, []*ast.File{f}, nil)
		if err != nil {
			t.Fatal(err)
		}
		a := &item{Kind: "inject", name: "Service", Source: "declaration.go:2"}
		plan := Plan{Entries: []*item{a}}
		if err = plan.addType(a, pkg.Scope().Lookup("Service")); err == nil {
			err = plan.resolve()
		}
		if err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("expected %q for %s, got %v", tc.reason, tc.fields, err)
		}
	}
	for _, args := range [][]string{nil, {"Reader", "shared"}, {"Reader", "separate", "separate"}} {
		a := item{Arguments: args}
		if err := a.contract(nil); err == nil {
			t.Fatal("invalid binding accepted", args)
		}
	}
}
