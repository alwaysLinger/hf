package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/config"
	"github.com/hyperf/hf/config/provider"
)

func TestRuntimeSources(t *testing.T) {
	r := config.New(nil)
	got, err := config.LoadRuntime(r, nil)
	if err != nil || got != (config.Runtime{HTTPAddr: "127.0.0.1:19503", MaxJSONBytes: 1 << 20, ShutdownGrace: 3 * time.Second}) {
		t.Fatal(got, err)
	}
	values, err := provider.Assemble(provider.Source{Name: "server", Load: func() map[string]any {
		return map[string]any{"shutdown": map[string]any{"grace": 500 * time.Millisecond}}
	}})
	if err != nil {
		t.Fatal(err)
	}
	r = config.New(values)
	r.Set("http.addr", "[::1]:0")
	r.Set("http.max_json_bytes", 256)

	got, err = config.LoadRuntime(r, nil)
	if err != nil || got != (config.Runtime{HTTPAddr: "[::1]:0", MaxJSONBytes: 256, ShutdownGrace: 500 * time.Millisecond}) {
		t.Fatal(got, err)
	}
	env := map[string]string{"HF_HTTP_MAX_JSON_BYTES": "1024", "HF_SHUTDOWN_GRACE": "2.5s", "HF_HTTP_ADDR": "localhost:8000"}
	got, err = config.LoadRuntime(r, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil || got != (config.Runtime{HTTPAddr: "localhost:8000", MaxJSONBytes: 1024, ShutdownGrace: 2500 * time.Millisecond}) {
		t.Fatal(got, err)
	}
	if r.Get("http.addr", nil) != "[::1]:0" {
		t.Fatal("LoadRuntime mutated config")
	}
}

func TestRuntimeInvalidInputs(t *testing.T) {
	if _, err := config.LoadRuntime(config.New(map[string]any{"http.addr": "host:8000"}), nil); err == nil {
		t.Fatal("silently ignored dotted key")
	}
	for _, addr := range []string{"localhost", "abc:65536", "127.0.0.1:-1", "http://example.com", "bad host:80", "[::1]", "localhost:http", "host:", "::1:8080", "bad.-host:8000"} {
		if config.ValidateHTTPAddr(addr) == nil {
			t.Fatal("accepted", addr)
		}
	}
	for _, addr := range []string{"localhost:0", ":8000", "[::1]:443", "127.0.0.1:65535", "local.shop-hf:80"} {
		if config.ValidateHTTPAddr(addr) != nil {
			t.Fatal("rejected", addr)
		}
	}
	for _, tc := range []struct {
		key   string
		value any
	}{
		{"http", nil}, {"shutdown", []string{}}, {"http.max_json_bytes", 0}, {"http.max_json_bytes", "256"},
		{"shutdown.grace", "0s"}, {"shutdown.grace", 2}, {"shutdown.grace", -time.Second}, {"http.addr", 123},
	} {
		r := config.New(nil)
		r.Set(tc.key, tc.value)
		if _, err := config.LoadRuntime(r, nil); err == nil {
			t.Fatal(tc)
		}
	}
	for _, tc := range [][2]string{{"HF_HTTP_MAX_JSON_BYTES", "0"}, {"HF_SHUTDOWN_GRACE", "-1s"}, {"HF_HTTP_MAX_JSON_BYTES", "999999999999999999999999"}, {"HF_HTTP_ADDR", "private-test-string"}, {"HF_HTTP_ADDR", ""}} {
		_, err := config.LoadRuntime(config.New(nil), func(k string) (string, bool) { return tc[1], k == tc[0] })
		if err == nil || !strings.Contains(err.Error(), tc[0]) || strings.Contains(err.Error(), "private-test-string") {
			t.Fatal(tc[0], err)
		}
	}
}

func TestHTTPTimeouts(t *testing.T) {
	r := config.New(nil)
	read, write, idle, err := r.HTTPTimeouts()
	if err != nil || read != 30*time.Second || write != 60*time.Second || idle != 90*time.Second {
		t.Fatal(read, write, idle, err)
	}
	dir := t.TempDir()
	putProfile(t, dir, "app", `{"http":{"read_timeout":"1s","write_timeout":"0s","idle_timeout":0}}`)
	putProfile(t, dir, "local", "{}")
	values, err := config.LoadProfile(nil, dir, "", func(k string) (string, bool) { return "350ms", k == "HF_CFG__HTTP__READ_TIMEOUT" })
	if err != nil {
		t.Fatal(err)
	}
	r = config.New(values)
	read, write, idle, err = r.HTTPTimeouts()
	if err != nil || read != 350*time.Millisecond || write != 0 || idle != 0 {
		t.Fatal(read, write, idle, err)
	}
	r.Set("http.read_timeout", time.Duration(0))
	r.Set("http.write_timeout", 2*time.Second)
	r.Set("http.idle_timeout", "0")
	read, write, idle, err = r.HTTPTimeouts()
	if err != nil || read != 0 || write != 2*time.Second || idle != 0 {
		t.Fatal(read, write, idle, err)
	}
	for _, key := range []string{"http.read_timeout", "http.write_timeout", "http.idle_timeout"} {
		if _, err := config.LoadRuntime(config.New(map[string]any{key: "1s"}), nil); err == nil {
			t.Error("accepted literal dotted key", key)
		}
		for _, v := range []any{nil, "", "private-value", "-1ms", -time.Second, 1, true} {
			invalid := config.New(nil)
			invalid.Set(key, v)
			if _, err := config.LoadRuntime(invalid, nil); err == nil || !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "private-value") {
				t.Errorf("key=%s value=%T err=%v", key, v, err)
			}
		}
	}
}
