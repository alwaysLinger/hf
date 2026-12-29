package aop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInvalidDeclarations(t *testing.T) {
	cfg := importConfig(t)
	const src = `package sample
import a "github.com/hyperf/hf/src/aop"
type T struct{}
func (*T) Run(name string) {}
func Trim(name *string){}
var _ = a.Bind((*T).Run, a.Before(Trim))
`
	for _, tc := range []struct{ name, from, to, want string }{
		{"bound method", "(*T).Run", "new(T).Run", "local function or method expression"},
		{"hook value", "a.Before(Trim)", "a.Hook{}", "expected Before, After, Around or Use"},
		{"dynamic hook", "a.Before(Trim)", "a.Before(func(name string){})", "requires a package function"},
		{"variable target", "var _ = a.Bind((*T).Run", "var run = (*T).Run; var _ = a.Bind(run", "local function or method expression"},
		{"unused binding", "var _", "var binding", "package-level"},
		{"indirect", "var _ = a.Bind((*T).Run, a.Before(Trim))", "func install(){ _=a.Bind((*T).Run,a.Before(Trim)) }", "package-level"},
		{"too many priorities", "a.Before(Trim)", "a.Before(Trim,1,2)", "at most one"},
		{"mixed duplicate", "func (*T) Run", "//hyperf:before Trim\nfunc (*T) Run", "duplicate advice"},
		{"no advice", ", a.Before(Trim)", "", "at least one"},
		{"invalid type", "name string", "name int", "cannot bind"},
	} {
		t.Run(tc.name, func(t *testing.T) { badSource(t, cfg, strings.Replace(src, tc.from, tc.to, 1), tc.want) })
	}
	for _, tc := range []struct{ name, call string }{
		{"escaped before", "_ = a.Before(Trim)"},
		{"escaped after", "_ = a.After(Trim)"},
		{"escaped around", "_ = a.Around(Trim)"},
		{"escaped use", "_ = a.Use(Trim)"},
		{"escaped match", `_ = a.Match("x")`},
		{"escaped with", `_ = a.Hook{}.With("k", 1)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			escaped := `package sample
import a "\x67ithub.com/hyperf/hf/src/aop"
func Trim(name *string){}
func install(){ ` + tc.call + ` }
`
			badSource(t, cfg, escaped, "package-level")
		})
	}
	t.Run("indirect hook With", func(t *testing.T) {
		dir := t.TempDir()
		helperSrc := filepath.Join(dir, "helper.go")

		if err := os.WriteFile(helperSrc, []byte(`package helper
import a "github.com/hyperf/hf/src/aop"
var H a.Hook
`), 0600); err != nil {
			t.Fatal(err)
		}
		helperArchive := helperExport(t, dir)
		baseCfg, err := os.ReadFile(cfg)
		if err != nil {
			t.Fatal(err)
		}
		combinedCfg := filepath.Join(dir, "importcfg")
		if err := os.WriteFile(combinedCfg, append(baseCfg, []byte("packagefile sample/helper="+helperArchive+"\n")...), 0600); err != nil {
			t.Fatal(err)
		}
		badSource(t, combinedCfg, `package sample
import "sample/helper"
func install() { _ = helper.H.With("k", 1) }
`, "package-level")
	})
}

func TestFloatIntegralConstants(t *testing.T) {
	cfg := importConfig(t)
	const src = `package sample
import (
 "context"
 a "github.com/hyperf/hf/src/aop"
)
func Trim(name *string) { *name = "2"+*name }
func Check(ctx context.Context, p a.Point) error {
 if a.SetArg(p,"name","3x") != nil { panic("argument") }; if err := p.Proceed(); err != nil { return err }
 v, _ := a.Result[string](p, 0.0)
 return a.SetResult(p, 0i, "1"+v)
}
func Read(ctx context.Context, name string) (string, error) { return name, nil }
var _ = a.Bind(Read, a.Before(Trim, -10.0), a.Around(Check, 10+0i))
`
	runWoven(t, strings.Replace(src, "package sample", "package main", 1)+`
func main() {
 if v,err:=Read(context.Background(), "x"); err != nil || v!="123x" { panic(v) }
}
`)
	for _, tc := range []struct{ name, idx string }{
		{"float out of range", "1.0"},
		{"negative float index", "-1.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			badSource(t, cfg, strings.Replace(src, "p, 0.0", "p, "+tc.idx, 1), "out of range")
		})
	}
}
