#!/usr/bin/env bash
# Exercise the generated runtime in a separate, relocated application.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE HF_ORDER_DIR HF_JOB_DIR
go version
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
go build -mod=readonly -o "$work/hf" ./cmd/hf
policy_tests=("$PWD"/configcenter/{repository,apollo_poll,etcd_mapping}_test.go)
cd "$work"
export GOPROXY=off GONOPROXY=none GOMODCACHE="$work/empty"
./hf new app example.org/observe
mv app moved
cd moved
mkdir policy
cp "${policy_tests[@]}" policy/
cat >observe_test.go <<'GO'
package main

import (
    "bytes"
    "context"
    "encoding/json"
    "errors"
    "net/http/httptest"
    "path/filepath"
    "strings"
    "sync/atomic"
    "testing"

    "example.org/observe/wired"
    "github.com/hyperf/hf/configcenter"
    "github.com/hyperf/hf/logger"
    "github.com/hyperf/hf/telemetry"
)

func TestM14Offline(t *testing.T) {
    t.Setenv("HF_ORDER_DIR", t.TempDir())
    check := func(err error) {
        t.Helper()
        if err != nil { t.Fatal(err) }
    }
    app, err := wired.Build()
    check(err)
    defer func() { check(app.Close()) }()

    var logs bytes.Buffer
    factory, err := logger.New(map[string]logger.Channel{"events": {Writer: &logs}})
    check(err)
    log, err := factory.Get("orders", "events")
    check(err)
    signals := telemetry.NewSignals(log)
    rec := telemetry.NewRecorder(signals.Observe)

    path := filepath.Join(t.TempDir(), "access")
    var allow atomic.Bool
    invalid := errors.New("invalid access setting")
    center, err := configcenter.NewWithHistory(configcenter.File{Path: path},
        func(ctx context.Context, snapshot configcenter.Snapshot) error {
            _, end := rec.Begin(ctx, "config", "private.apply")
            switch string(snapshot.Data) {
            case "open": allow.Store(true)
            case "closed": allow.Store(false)
            default:
                end("private failure")
                return invalid
            }
            end("ok")
            return nil
        }, 2)
    check(err)
    update := func(value string) string {
        t.Helper()
        check(configcenter.WriteFile(path, []byte(value)))
        changed, err := center.Refresh(t.Context())
        check(err)
        current, ok := center.Current()
        if !changed || !ok || string(current.Data) != value { t.Fatal("not applied") }
        return current.Version
    }

    // Keep one generated app alive while switching the admission policy.
    request := func(want int) {
        t.Helper()
        r := httptest.NewRequest("GET", "/orders/42?private=1", nil)
        ctx, done := rec.Begin(t.Context(), "http", r.RequestURI)
        w := httptest.NewRecorder()
        if allow.Load() {
            child, end := rec.Begin(ctx, "server", "private.checkout")
            app.HTTP.ServeHTTP(w, r.WithContext(child))
            end("ok")
            done("ok")
            if !strings.Contains(w.Body.String(), `"label":"order-cn-42"`) { t.Fatal("missing generated order") }
        } else {
            w.WriteHeader(503)
            done("error")
        }
        if w.Code != want { t.Fatalf("status %d, want %d", w.Code, want) }
    }
    a := update("open")
    request(200)
    b := update("closed")
    request(503)
    check(center.Rollback(t.Context(), b, a))
    if !center.Pinned() { t.Fatal("rollback not pinned") }
    request(200)
    check(configcenter.WriteFile(path, []byte("private.invalid")))
    if !errors.Is(center.Resume(t.Context(), a), invalid) || !center.Pinned() { t.Fatal("lost last good state") }
    request(200)
    check(configcenter.WriteFile(path, []byte("closed")))
    check(center.Resume(t.Context(), a))
    current, ok := center.Current()
    if !ok || current.Version != b || center.Pinned() { t.Fatal("resume failed") }
    request(503)

    w := httptest.NewRecorder()
    signals.Prometheus().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
    for _, sample := range []string{
        `hf_operations_total{role="http"} 5`, `hf_operation_errors_total{role="http"} 2`,
        `hf_operations_total{role="config"} 5`, `hf_operation_errors_total{role="config"} 1`,
        `hf_operation_duration_seconds_count{role="server"} 3`,
    } {
        if !strings.Contains(w.Body.String(), sample+"\n") { t.Fatal("missing", sample) }
    }
    if strings.Contains(logs.String(), "private") || strings.Contains(w.Body.String(), "private") { t.Fatal("private field leaked") }
    parents := map[string]string{}
    children := map[string]string{}
    for _, line := range bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n")) {
        var fields map[string]any
        check(json.Unmarshal(line, &fields))
        key := fields["request_id"].(string) + ":" + fields["trace_id"].(string)
        switch fields["role"] {
        case "http": parents[key] = fields["span_id"].(string)
        case "server": children[key] = fields["parent_span_id"].(string)
        }
    }
    if len(parents) != 5 || len(children) != 3 { t.Fatal("unexpected correlation count") }
    for key, id := range children {
        if id == "" || parents[key] != id { t.Fatal("broken parent link") }
    }
    t.Log("offline application: config reload, rollback, resume, correlated logs and role metrics verified")
}
GO

../hf check .
go list -mod=readonly -deps -test -f '{{if and .Module (not .Module.Main)}}{{.Module.Path}}{{end}}' ./... |
    sort -u > ../dependencies
[[ "$(cat ../dependencies)" == "github.com/hyperf/hf" ]]
go vet -mod=readonly ./...
go test -race -mod=readonly -count=1 -v -run '^(Example|TestCenterRepository|TestGroupRepository|TestApolloPoll|TestEtcdMapping)$' ./policy | tee ../policy-result
grep -q '^--- PASS: Example ' ../policy-result
grep -q '^--- PASS: TestCenterRepository ' ../policy-result
grep -q '^--- PASS: TestGroupRepository ' ../policy-result
for name in refresh invalid empty cancel; do
    grep -q "^[[:space:]]*--- PASS: TestEtcdMapping/$name " ../policy-result
done
for name in protocol rollback manual; do
    grep -q "^[[:space:]]*--- PASS: TestApolloPoll/$name " ../policy-result
done
for name in startup replace invalid cancel concurrent; do
    grep -q "^[[:space:]]*--- PASS: TestCenterRepository/$name " ../policy-result
done
go test -race -mod=readonly -count=1 -v -run '^TestM14Offline$' . | tee ../result
grep -q '^--- PASS: TestM14Offline ' ../result
go build -mod=readonly -trimpath -o ../orders .
cd ..
export HF_ORDER_DIR="$work/db"
./orders order 42 | grep -F '"label":"order-cn-42"'
echo "relocated offline framework: no module proxy or OpenTelemetry SDK required"
