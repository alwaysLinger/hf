package aopcompiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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

func TestRejectRules(t *testing.T) {
	cfg := importConfig(t)
	const code = `package sample
import ("context";a "github.com/hyperf/hf/aop")
var pattern="S.*"
type S struct{}
func (S) Read(n int){}
func (S) Write(key int){}
func Hook(_ context.Context,p a.Point)error{a.SetArg(p,"n",1);return p.Proceed()}
var _=a.Weave(a.Match("S.R*"),a.WithAspect(a.Func(Hook)))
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
		{`a.Match("S.R*")`, `a.Match("S.R*").Exclude("S.Write")`, "no targets"},
		{`a.Match("S.R*")`, `a.Match("S.R*").Exclude("S.R*")`, "removes all"},
	} {
		t.Run(tc.to, func(t *testing.T) { badSource(t, cfg, strings.Replace(code, tc.from, tc.to, 1), tc.want) })
	}
}
