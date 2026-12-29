package aop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTargetConstants(t *testing.T) {
	cfg := importConfig(t)
	t.Setenv("GOARCH", "386")
	const src = `package sample
import ("unsafe"; a "github.com/hyperf/hf/src/aop")
func Read(){}
func Hook(width uintptr,max uint32,weight float32,small bool){}
var _ = a.Bind(Read, a.Before(Hook).
 With("width",unsafe.Sizeof(uintptr(0))).
 With("max",uint32(^uintptr(0))).
 With("weight",1.000000059604644775390626).
 With("small",unsafe.Sizeof(uintptr(0))==4))
`
	path := filepath.Join(t.TempDir(), "width.go")
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	err := Compile("sample", moduleRoot(t, path), []string{"-importcfg", cfg, path}, func(args []string) error {
		data, err := os.ReadFile(args[len(args)-1])
		if err != nil {
			return err
		}
		if !strings.Contains(string(data), "Hook(4, 4294967295, 1.0000001, true)") {
			t.Fatalf("unexpected constants:\n%s", data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUnsupportedGOARCH(t *testing.T) {
	t.Setenv("GOARCH", "bogus")
	const src = `package sample
func Hook(n *int){}
//hyperf:before Hook
func Run(n int){}
`
	path := filepath.Join(t.TempDir(), "arch.go")
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	err := Compile("sample", moduleRoot(t, path), []string{path}, func([]string) error {
		t.Fatal("compiler should not run for unsupported GOARCH")
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), `unsupported GOARCH "bogus"`) {
		t.Fatalf("want unsupported GOARCH error, got %v", err)
	}
}

func TestRejectOptions(t *testing.T) {
	const code = `package sample
func Hook(name *string, limit int8){}
//hyperf:before Hook limit=1
func Run(name string){}
`
	for _, tc := range []struct{ args, want string }{
		{"limit=128", "overflows"}, {"limit=-129", "overflows"}, {"limit=1.5", "int8"}, {"limit=true", "int8"},
		{"limit=1 limit=2", "duplicate"}, {"limt=1", "unknown"}, {"name=\"x\" limit=1", "business parameter"},
		{"limit=run()", "literal"}, {"limit=\"unterminated", "literal"}, {"limit=1+2", "literal"},
		{"priority=1 priority=1", "duplicate"}, {"limit=1 priority=2 extra=3", "unknown"},
	} {
		t.Run(tc.args, func(t *testing.T) { badSource(t, "", strings.Replace(code, "limit=1", tc.args, 1), tc.want) })
	}
	cfg := importConfig(t)
	for _, tc := range []struct{ from, to, want string }{
		{"Check(c context.Context,p a.Point)", "Check(c context.Context,p a.Point,event string)", "missing option"},
		{"aspect Check", "aspect Check c=1", "reserved"},
		{"aspect Check", "aspect Check p=1", "reserved"},
		{"aspect Check", "aspect Check name=1", "unknown"},
	} {
		t.Run(tc.to, func(t *testing.T) { badSource(t, cfg, strings.Replace(sample, tc.from, tc.to, 1), tc.want) })
	}
}

func TestRejectRules(t *testing.T) {
	cfg := importConfig(t)
	const code = `package sample
import a "github.com/hyperf/hf/src/aop"
var pattern="S.*"
type S struct{}
func (S) Read(n int){}
func (S) Write(key int){}
func Hook(n *int,by int8){}
var _=a.Bind(a.Match("S.R*"),a.Before(Hook).With("by",1))
`
	for _, tc := range []struct{ from, to, want string }{
		{`"S.R*"`, `"S.R*","S.Missing"`, "S.Missing"},
		{`"S.R*"`, `"S.*"`, "S.Write"},
		{`"S.R*"`, `"S.*.Read"`, "invalid pattern"},
		{`"S.R*"`, `"*.R?"`, "invalid pattern"},
		{`"S.R*"`, `"S."`, "invalid pattern"},
		{`"S.R*"`, `"Read"`, "no targets"},
		{`"S.R*"`, "pattern", "constant"},
		{`"S.R*"`, "", "at least one pattern"},
		{`"by",1`, `"by",len(pattern)`, "constant"},
		{`"by",1`, `"by",int64(1)`, "int64"},
		{`"by",1`, `"by",500`, "overflows"},
		{`"by",1`, `pattern,1`, "constant"},
		{`"by",1`, `"priority",1`, "priority"},
		{`.With("by",1)`, `.With("by",1).With("by",2)`, "duplicate"},
		{"func (S) Read", "//hyperf:before Hook by=1\nfunc (S) Read", "duplicate advice"},
	} {
		t.Run(tc.to, func(t *testing.T) { badSource(t, cfg, strings.Replace(code, tc.from, tc.to, 1), tc.want) })
	}
}

func TestExclude(t *testing.T) {
	cfg := importConfig(t)
	const code = `package sample
import a "github.com/hyperf/hf/src/aop"
func GetOne(n int){}
func GetAll(){}
func Trace(n int){}
func Other(){}
var _ = a.Bind(a.Match("Get*").Exclude("GetAll"),a.Before(Trace))
var _ = a.Bind(GetAll,a.Before(Other))
`
	badSource(t, cfg, strings.Replace(code, `"GetAll"`, `"Missing"`, 1), "no targets")
	badSource(t, cfg, strings.Replace(code, `"GetAll"`, `"Get*"`, 1), "all targets")
	file := filepath.Join(t.TempDir(), "input.go")
	if err := os.WriteFile(file, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Compile("sample", moduleRoot(t, file), []string{"-importcfg", cfg, file}, func(args []string) error {
		b, err := os.ReadFile(args[len(args)-1])
		if !strings.Contains(string(b), "Other()") || !strings.Contains(string(b), "Trace(hf_arg0)") {
			t.Fatal(string(b))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestResultControls(t *testing.T) {
	cfg := importConfig(t)
	for _, tc := range []struct{ use, want string }{{"a.ClearError(p)", "last result"}, {"a.SetValue(p,1)", "got int"}, {"go a.Error(p)", "synchronous"}} {
		badSource(t, cfg, `package sample
import a "github.com/hyperf/hf/src/aop"
func Wrap(p a.Point){`+tc.use+`}
//hyperf:aspect Wrap
func Run()string{return ""}
`, tc.want)
	}
}
