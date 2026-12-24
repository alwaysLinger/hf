package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/config"
)

func putProfile(t *testing.T, dir, name, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestM16ProfileLayers(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "config")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	putProfile(t, dir, "app", `{"app":{"name":"base","tag":"dev","ids":[1,2,3],"legacy":"remove"},"http":{"addr":"localhost:80","max_json_bytes":200},"shutdown":{"grace":"1s"}}`)
	putProfile(t, dir, "local", `{"app":{"name":"local","ids":[-3],"legacy":null},"http":{"max_json_bytes":300}}`)
	putProfile(t, dir, "prod-east", `{"app":{"name":"prod","ids":[]}}`)
	defaults := map[string]any{"app": map[string]any{"name": "default", "tag": "provider", "build": 8}, "nested": []any{map[string]any{"x": true}}}
	t.Chdir(root)
	env := map[string]string{"HF_CFG__APP__NAME": "runtime", "HF_CFG__HTTP__MAX_JSON_BYTES": "400", "HF_HTTP_MAX_JSON_BYTES": "500"}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	values, err := config.LoadProfile(defaults, "", "", lookup)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"name": "runtime", "tag": "dev", "build": 8, "ids": []any{-3}, "legacy": nil}
	if !reflect.DeepEqual(values["app"], want) {
		t.Fatal("merge", values["app"])
	}
	cfg := config.New(values)
	if cfg.Get("http.max_json_bytes", nil) != 400 || cfg.Get("app.legacy", "fallback") != nil {
		t.Fatal("override")
	}
	runtime, err := config.LoadRuntime(cfg, lookup)
	if err != nil || runtime.HTTPAddr != "localhost:80" || runtime.MaxJSONBytes != 500 || runtime.ShutdownGrace != time.Second {
		t.Fatal("runtime", runtime, err)
	}
	values["nested"].([]any)[0].(map[string]any)["x"] = false
	values["app"].(map[string]any)["build"] = 42
	copy := config.New(defaults)
	if copy.Get("nested.0.x", nil) != true || copy.Get("app.name", nil) != "default" || copy.Get("app.build", nil) != 8 {
		t.Fatal("default mutation")
	}
	other, err := config.LoadProfile(nil, dir, "prod-east", nil)
	if err != nil {
		t.Fatal(err)
	}
	prod := config.New(other)
	if prod.Get("app.name", nil) != "prod" || prod.Has("app.build") || !reflect.DeepEqual(prod.Get("app.ids", nil), []any{}) {
		t.Fatal("profile isolation")
	}
	t.Log("profiles: defaults -> app -> local -> typed environment, arrays replaced, runtime wins")
}

func TestM16ProfileValidation(t *testing.T) {
	dir := t.TempDir()
	const secret = "SECRET_PRIVATE"
	reject := func(defaults map[string]any, env string) {
		t.Helper()
		v, err := config.LoadProfile(defaults, dir, env, nil)
		if err == nil || v != nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), dir) {
			t.Fatal("bad error or partial config")
		}
	}
	reject(nil, "local")
	putProfile(t, dir, "app", "{}")
	reject(nil, "local")
	for _, bad := range []string{"app", "APP", "../local", "local.json", "a/b", "foo\\bar", " ", "-root", "a\x00b", strings.Repeat("a", 65)} {
		reject(nil, bad)
	}
	malformed := []string{
		"", `[]`, `null`, `{"name":123`, `{"s":"SECRET_PRIVATE","missing":SECRET_PRIVATE}`,
		`{"a":null,"a":false}`, `{"k":[{"a":2,"\u0061":1}]}`, `{"a":1}{}`, `{} SECRET_PRIVATE`,
		`{"a.b":1}`, `{"*":false}`, `{"foo__bar":1}`, `{"Foo":1}`, `{"":1}`, `{"1":0}`,
		`{"n":99999999999999999999999999999999}`, `{"n":1e9999}`, `{"n":01}`, "{\"bad\":\"\xff\"}",
		`{"a":` + strings.Repeat("[", 33) + strings.Repeat("]", 33) + "}", strings.Repeat(" ", 1<<20) + "{}",
	}
	for i, raw := range malformed {
		putProfile(t, dir, "local", raw)
		if _, err := config.LoadProfile(nil, dir, "local", nil); err == nil || strings.Contains(err.Error(), secret) {
			t.Fatalf("failed case %d", i)
		}
	}
	putProfile(t, dir, "local", "{}")
	cyclic := map[string]any{}
	cyclic["self"] = cyclic
	for _, v := range []map[string]any{cyclic, {"a.b": "value"}, {"bad": []byte{1}}, {"bad": []any{map[string]any{"bad__key": 1}}}} {
		reject(v, "local")
	}
	putProfile(t, dir, "app", `{"a":1,"a":2}`)
	reject(nil, "local")
	putProfile(t, dir, "app", "{}")
	if err := os.Mkdir(filepath.Join(dir, "directory.json"), 0700); err != nil {
		t.Fatal(err)
	}
	reject(nil, "directory")
	if err := os.Symlink("app.json", filepath.Join(dir, "link.json")); err == nil {
		reject(nil, "link")
	}
	t.Log("invalid profile files rejected without disclosing values")
}

func TestM16ProfileEnvironment(t *testing.T) {
	dir := t.TempDir()
	putProfile(t, dir, "app", `{"tree":{"name":"A","try_count":2,"enabled":false,"rate":0.3},"blank":null,"items":[{"name":"item"}]}`)
	putProfile(t, dir, "local", "{}")
	defaults := map[string]any{"small": int8(7), "timeout": time.Second, "scale": float32(0)}
	env := map[string]string{
		"HF_CFG__TREE__NAME": "", "HF_CFG__TREE__TRY_COUNT": "-4", "HF_CFG__TREE__ENABLED": "true",
		"HF_CFG__TREE__RATE": "1.5", "HF_CFG__SMALL": "-128", "HF_CFG__TIMEOUT": "250ms", "HF_CFG__SCALE": "0.25",
		"HF_CFG__EXTRA": "ignore", "HF_CFG__BLANK": "ignore", "HF_CFG__ITEMS": "ignore",
	}
	var reads []string
	lookup := func(k string) (string, bool) { reads = append(reads, k); v, ok := env[k]; return v, ok }
	values, err := config.LoadProfile(defaults, dir, "local", lookup)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"HF_CFG__SCALE", "HF_CFG__SMALL", "HF_CFG__TIMEOUT", "HF_CFG__TREE__ENABLED", "HF_CFG__TREE__NAME", "HF_CFG__TREE__RATE", "HF_CFG__TREE__TRY_COUNT"}
	if !slices.Equal(reads, want) {
		t.Fatalf("lookups %v", reads)
	}
	cfg := config.New(values)
	for k, v := range map[string]any{"tree.name": "", "tree.try_count": -4, "tree.enabled": true, "tree.rate": 1.5, "small": int8(-128), "timeout": 250 * time.Millisecond, "scale": float32(0.25), "items.0.name": "item"} {
		if got := cfg.Get(k, nil); got != v {
			t.Errorf("key %s: value or type mismatch", k)
		}
	}
	for _, tc := range [][2]string{{"TREE__NAME", "\xff"}, {"TREE__ENABLED", "True"}, {"TREE__ENABLED", "1"}, {"TREE__TRY_COUNT", "04"}, {"TREE__TRY_COUNT", "1.2"}, {"TREE__TRY_COUNT", "+1"}, {"TREE__TRY_COUNT", " 1"}, {"TREE__TRY_COUNT", "99999999999999999999999"}, {"TREE__RATE", "NaN"}, {"SCALE", "1e100"}, {"SMALL", "128"}, {"TIMEOUT", "secret-value"}} {
		key := "HF_CFG__" + tc[0]
		out, e := config.LoadProfile(defaults, dir, "local", func(k string) (string, bool) { return tc[1], k == key })
		if out != nil || e == nil || !strings.Contains(e.Error(), key) || strings.Contains(e.Error(), "secret-value") {
			t.Fatal("failed environment validation", key, e)
		}
	}
	t.Log("typed overrides: declared keys only, invalid values rejected")
}
