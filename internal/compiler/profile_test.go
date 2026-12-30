package compiler

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestM16CompilerProfile(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	root := t.TempDir()
	framework, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(root, name)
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
	write("go.mod", fmt.Sprintf(`module example.org/m16

go 1.26.0

require github.com/hyperf/hf v0.0.0
replace github.com/hyperf/hf => %q
`, framework))
	const primary = "modules/app/defaults.go"
	const first = `package app
//hyperf:config %s
func ConfigProvider() map[string]any {
    return map[string]any{"m16": map[string]any{"label": "from-provider", "retained": true}}
}
`
	const secondary = "modules/extra/defaults.go"
	const second = `package extra
//hyperf:config %s
func ConfigProvider() map[string]any {
    return map[string]any{"m16": map[string]any{"count": 1}}
}
`
	write(primary, fmt.Sprintf(first, "10"))
	write(secondary, fmt.Sprintf(second, "20"))
	generate := func(check, wantProfile bool) {
		t.Helper()
		p, err := Generate(root, check)
		if err != nil {
			t.Fatal(err)
		}
		if p.UsesProfile() != wantProfile {
			t.Fatal("unexpected profile mode")
		}
	}
	generate(false, false)
	base, manifest := read("zz_hyperf.gen.go"), read("manifest.json")
	if bytes.Contains(base, []byte("LoadProfile")) || bytes.Contains(base, []byte(`"os"`)) || bytes.Contains(manifest, []byte("profile")) {
		t.Fatal("profile code or metadata leaked into legacy output")
	}

	// Generation should work before deployment has supplied any JSON files.
	write(primary, fmt.Sprintf(first, "profile 10"))
	generate(false, true)
	generate(true, true)
	code := string(read("zz_hyperf.gen.go"))
	if strings.Count(code, "config.LoadProfile(") != 1 || !bytes.Contains(read("manifest.json"), []byte(`"profile": true`)) {
		t.Fatal("expected exactly one startup load and the profile declaration")
	}
	for _, term := range []string{"provider.Assemble(", secondary, primary, "config.LoadProfile(", "kernel.BuildContext(ctx,"} {
		var found bool
		_, code, found = strings.Cut(code, term)
		if !found {
			t.Fatal("incorrect build order at", term)
		}
	}
	write("deploy/app.json", `{"m16":{"label":"from-app"}}`)
	write("deploy/staging.json", `{"m16":{"label":"from-staging"}}`)
	write("wired/assembly_test.go", `package wired
import (
    "context"
    "errors"
    "testing"
    "strings"
)
func TestAssembly(t *testing.T) {
    t.Setenv("HF_CONFIG_DIR", "../deploy")
    t.Setenv("HF_ENV", "staging")
    t.Setenv("HF_CFG__M16__COUNT", "17")
    t.Setenv("HF_HTTP_ADDR", "127.0.0.1:0")
    t.Setenv("HF_HTTP_MAX_JSON_BYTES", "256")
    t.Setenv("HF_SHUTDOWN_GRACE", "1s")
    app, err := Build()
    if err != nil { t.Fatal(err) }
    defer app.Close()
    if app.Config.Get("m16.label", nil) != "from-staging" || app.Config.Get("m16.retained", nil) != true ||
        app.Config.Get("m16.count", nil) != 17 || app.Runtime().MaxJSONBytes != 256 {
        t.Fatal("profile did not reach kernel")
    }
    t.Setenv("HF_ENV", "missing")
    // Cancellation must win before reading a missing profile.
    ctx, cancel := context.WithCancel(t.Context())
    cancel()
    if bad, err := BuildContext(ctx); bad != nil || !errors.Is(err, context.Canceled) {
        t.Fatal("cancellation lost", err)
    }
    if bad, err := BuildContext(nil); bad != nil || err == nil {
        t.Fatal("missing context accepted")
    }
    if bad, err := Build(); bad != nil || err == nil || !strings.Contains(err.Error(), "missing.json") {
        t.Fatal("missing profile must fail before kernel startup")
    }
}
`)
	cmd := exec.Command("go", "test", "-count=1", "./wired")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	write(primary, fmt.Sprintf(first, "10 profile"))
	generate(false, true)
	write(primary, fmt.Sprintf(first, "10"))
	generate(false, false)
	unchanged := func() {
		t.Helper()
		if !bytes.Equal(base, read("zz_hyperf.gen.go")) || !bytes.Equal(manifest, read("manifest.json")) {
			t.Fatal("previous assembly changed")
		}
	}
	unchanged()
	t.Log("profile opt-in: provider order, generated startup, missing file and legacy bytes verified")

	reject := func(fragments ...string) {
		t.Helper()
		_, err := Generate(root, false)
		for _, f := range fragments {
			if err == nil || !strings.Contains(err.Error(), f) {
				t.Fatalf("expected %q, got %v", f, err)
			}
		}
		unchanged()
	}
	write(primary, fmt.Sprintf(first, "profile profile"))
	reject(primary+":3", "duplicate config profile option")
	write(primary, fmt.Sprintf(first, "10 profile 20"))
	reject(primary+":3", "unexpected config option")
	write(primary, "package app\n//hyperf:config profile\nfunc ConfigProvider() int { return 1 }\n")
	reject(primary+":3", "ConfigProvider must be func() map[string]any")
	write(primary, "package app\n//hyperf:provide profile\nfunc Service() *int { return new(int) }\n")
	reject(primary+":3", "unexpected provide option")
	write(primary, fmt.Sprintf(first, "profile"))
	write(secondary, fmt.Sprintf(second, "20 profile"))
	reject(primary+":3", secondary+":3", "duplicate config profile")
	write(secondary, fmt.Sprintf(second, "20"))
	write(primary, `package app
//hyperf:component
import _ "example.org/m16/plugin"
`)
	write("plugin/provider.go", fmt.Sprintf(first, "profile"))
	reject(primary+":2", "example.org/m16/plugin/provider.go:3", "external component cannot enable config profile")
	t.Log("duplicate and external config profiles rejected with source locations, previous assembly preserved")
}
