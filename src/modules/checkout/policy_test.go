package checkout

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/configcenter"
	"github.com/huangdijia/hyperf-go/src/telemetry"
)

func TestM14PolicySchema(t *testing.T) {
	parse := func(raw string) (*receiptPolicy, error) {
		return parsePolicy(configcenter.Snapshot{Version: "release", Data: []byte(raw)})
	}
	for _, tt := range []struct {
		body string
		want receiptPolicy
	}{
		{`{"enabled":true,"timeout_ms":50}`, receiptPolicy{true, 50 * time.Millisecond, "release"}},
		{`{"timeout_ms":"1500","enabled":"false"}`, receiptPolicy{false, 1500 * time.Millisecond, "release"}},
		{`{"enabled":"true","timeout_ms":500}`, receiptPolicy{true, 500 * time.Millisecond, "release"}},
	} {
		got, err := parse(tt.body)
		if err != nil || got == nil || *got != tt.want {
			t.Fatal(tt.body, got, err)
		}
	}
	for _, raw := range []string{
		`null`, `[]`, `{}`, `{"enabled":true}`, `{"Enabled":true,"timeout_ms":500}`,
		`{"enabled":true,"timeout_ms":500,"other":false}`, `{"enabled":true,"\u0065nabled":false,"timeout_ms":500}`,
		`{"enabled":1,"timeout_ms":500}`, `{"enabled":"True","timeout_ms":500}`, `{"enabled":null,"timeout_ms":500}`,
		`{"enabled":true,"timeout_ms":null}`, `{"enabled":false,"timeout_ms":49}`, `{"enabled":true,"timeout_ms":"1501"}`,
		`{"enabled":true,"timeout_ms":1e3}`, `{"enabled":true,"timeout_ms":"050"}`, `{"enabled":true,"timeout_ms":"+50"}`,
		`{"enabled":true,"timeout_ms":18446744073709551615}`, `{"enabled":true,"timeout_ms":500}{}`,
	} {
		if got, err := parse(raw); got != nil || !errors.Is(err, configcenter.ErrInvalid) {
			t.Errorf("accepted %s: %v %v", raw, got, err)
		}
	}
}

func TestM14PolicySources(t *testing.T) {
	const endpoint = "http://localhost"
	for kind, want := range map[string]configcenter.Source{
		"": configcenter.File{Path: endpoint}, "file": configcenter.File{Path: endpoint},
		"etcd":   configcenter.Etcd{URL: endpoint, Key: "/hyperf/receipts"},
		"nacos":  configcenter.Nacos{URL: endpoint, DataID: "receipts.json", Group: "DEFAULT_GROUP"},
		"apollo": configcenter.Apollo{URL: endpoint, AppID: "shop", Cluster: "default", Namespace: "receipts"},
	} {
		if got, err := policySource(kind, endpoint); err != nil || got != want {
			t.Errorf("%q: %v %v", kind, got, err)
		}
		if _, err := policySource(kind, ""); err == nil {
			t.Errorf("%q missing location", kind)
		}
	}
	if _, err := policySource("unknown", endpoint); !errors.Is(err, configcenter.ErrInvalid) {
		t.Fatal(err)
	}
	t.Setenv("HF_POLICY_KIND", "apollo")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/configs/shop/default/receipts" {
			t.Error(r.Method, r.URL.Path)
		}
		fmt.Fprint(w, `{"releaseKey":"a1","configurations":{"enabled":"true","timeout_ms":"250"}}`)
	}))
	defer srv.Close()
	t.Setenv("HF_POLICY_SOURCE", srv.URL)
	p, err := loadPolicies(t.Context(), new(telemetry.Recorder))
	if err != nil {
		t.Fatal(err)
	}
	if v := p.active.Load(); p.interval != 2*time.Second || v == nil || *v != (receiptPolicy{true, 250 * time.Millisecond, "a1"}) {
		t.Fatal(v)
	}
	t.Log("Apollo HTTP fixture: shop/default/receipts string fields applied with release key")
}

func TestM14PolicyControl(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private-policy.json")
	t.Setenv("HF_POLICY_SOURCE", path)
	t.Setenv("HF_POLICY_KIND", "file")
	token := strings.Repeat("x", 32)
	auth := "Bearer " + token
	t.Setenv("HF_POLICY_TOKEN", token)
	rec := new(telemetry.Recorder)
	ctx := t.Context()
	write := func(data string) {
		t.Helper()
		if err := configcenter.WriteFile(path, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"secret":"do-not-log"}`)
	if p, err := loadPolicies(ctx, rec); p != nil || err == nil || strings.Contains(err.Error(), "private-policy") || strings.Contains(err.Error(), "do-not-log") {
		t.Fatal("startup accepted or disclosed an invalid policy")
	}
	write(`{"enabled":true,"timeout_ms":500}`)
	p, err := loadPolicies(ctx, rec)
	if err != nil || p.interval != 200*time.Millisecond {
		t.Fatal(err)
	}
	first := p.active.Load()
	write(`{"enabled":false,"timeout_ms":100}`)
	if changed, err := p.center.Refresh(ctx); err != nil || !changed {
		t.Fatal(changed, err)
	}
	second := p.active.Load()
	if !first.enabled || second.enabled || first.version == second.version {
		t.Fatal("invalid snapshot switch")
	}
	call := func(method, body string, status int, headers ...string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/policy", strings.NewReader(body))
		for _, v := range headers {
			req.Header.Add("Authorization", v)
		}
		w := httptest.NewRecorder()
		p.control(w, req)
		if w.Code != status {
			t.Fatalf("want %d, got %d", status, w.Code)
		}
		for _, s := range []string{token, "private-policy", "do-not-log", "enabled", "timeout_ms"} {
			if strings.Contains(w.Body.String(), s) {
				t.Fatal("control response disclosed credentials or policy data")
			}
		}
		if status != 200 && (strings.Contains(w.Body.String(), first.version) || strings.Contains(w.Body.String(), second.version)) {
			t.Fatal("failed request disclosed versions")
		}
		return w
	}
	action := func(expected, target string) string {
		return fmt.Sprintf(`{"expected":%q,"rollback":%q}`, expected, target)
	}
	resume := func(expected string) string { return fmt.Sprintf(`{"expected":%q,"resume":true}`, expected) }
	rollback := action(second.version, first.version)

	for _, headers := range [][]string{nil, {"Bearer incorrect"}, {auth, auth}} {
		call("POST", rollback, 403, headers...)
	}
	p.token = ""
	call("GET", "", 404)
	p.token = token[:31]
	call("GET", "", 404, "Bearer "+p.token)
	p.token = token
	if w := call("PUT", rollback, 405, auth); w.Header().Get("Allow") != "GET, POST" {
		t.Fatal("method contract")
	}
	for _, body := range []string{
		`{}`, `{"resume":true}`, `{"expected":"x","resume":"true"}`,
		`{"expected":"x","resume":true,"resume":true}`,
		`{"expected":"x","rollback":"y","resume":true}`,
		strings.Repeat(" ", 16384) + rollback,
	} {
		call("POST", body, 400, auth)
	}
	call("POST", action(first.version, second.version), 409, auth)
	call("POST", action(second.version, "missing"), 409, auth)
	if p.active.Load() != second || p.center.Pinned() {
		t.Fatal("failed requests changed policy")
	}
	call("POST", rollback, 200, auth)
	var state struct {
		Versions []string
		Pinned   bool
	}
	w := call("GET", "", 200, auth)
	if json.Unmarshal(w.Body.Bytes(), &state) != nil || !state.Pinned || !slices.Equal(state.Versions, []string{first.version, second.version}) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("incorrect status response")
	}
	call("POST", rollback, 409, auth)
	call("POST", resume(second.version), 409, auth)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	call("POST", resume(first.version), 503, auth)
	if !p.center.Pinned() || *p.active.Load() != *first {
		t.Fatal("missing source dropped pin")
	}
	write(`{"secret":"do-not-log"}`)
	call("POST", resume(first.version), 503, auth)
	if !p.center.Pinned() || *p.active.Load() != *first {
		t.Fatal("failed resume dropped pin")
	}
	write(`{"enabled":false,"timeout_ms":100}`)
	call("POST", resume(first.version), 200, auth)
	if p.center.Pinned() || *p.active.Load() != *second {
		t.Fatal("resume did not follow source")
	}
	if stats := rec.Snapshot(); stats.Errors != 2 || stats.Calls != 6 {
		t.Fatal("missing or repeated apply observations", stats)
	}
	t.Log("policy control: invalid startup refused; private auth, stale rollback, missing/invalid source and recovery verified")
}
