package aop

import (
	"os"
	"os/exec"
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
		{"hook value", "a.Before(Trim)", "a.Hook{}", "expected Before or Around"},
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
		{"escaped around", "_ = a.Around(Trim)"},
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
		helperArchive := filepath.Join(dir, "helper.a")
		if err := os.WriteFile(helperSrc, []byte(`package helper
import a "github.com/hyperf/hf/src/aop"
var H a.Hook
`), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "go", "tool", "compile", "-p", "sample/helper", "-pack", "-importcfg", cfg, "-o", helperArchive, helperSrc)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("compile helper: %v\n%s", err, out)
		}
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
func Trim(name *string) {}
func Check(ctx context.Context, p a.Point) error {
 if err := p.Proceed(); err != nil { return err }
 v, _ := a.Result[string](p, 0.0)
 return a.SetResult(p, 0i, v)
}
func Read(ctx context.Context, name string) (string, error) { return name, nil }
var _ = a.Bind(Read, a.Before(Trim, -10.0), a.Around(Check, 10+0i))
`
	path := filepath.Join(t.TempDir(), "float_int.go")
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	err := Compile("sample", moduleRoot(t, path), []string{"-importcfg", cfg, path}, func(args []string) error {
		var generated string
		for _, arg := range args {
			if filepath.Base(arg) == "hf_entries.go" {
				data, err := os.ReadFile(arg)
				if err != nil {
					return err
				}
				generated = string(data)
				break
			}
		}
		checkPos := strings.Index(generated, "Check,")
		trimPos := strings.Index(generated, "Trim(&")
		if checkPos < 0 || trimPos <= checkPos {
			t.Fatalf("unexpected hook order:\n%s", generated)
		}
		if !strings.Contains(generated, "Output(0,") {
			t.Fatalf("expected Output(0, slot in wrapper:\n%s", generated)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, idx string }{
		{"float out of range", "1.0"},
		{"negative float index", "-1.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			badSource(t, cfg, strings.Replace(src, "p, 0.0", "p, "+tc.idx, 1), "out of range")
		})
	}
}
