package sentry

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hyperf/hyperf-go/src/event"
	"github.com/hyperf/hyperf-go/src/telemetry"
	"github.com/hyperf/hyperf-go/src/web"
)

func TestSentryHTTPTransaction(t *testing.T) {
	type payload struct {
		Transaction string
		Info        map[string]string `json:"transaction_info"`
		Request     map[string]any
		Contexts    struct {
			Trace map[string]any
		}
	}
	var mu sync.Mutex
	var events []payload
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		lines := bytes.Split(raw, []byte{'\n'})
		var item map[string]any
		var tx payload
		if err != nil || bytes.Contains(raw, []byte("canary")) || len(lines) != 4 ||
			json.Unmarshal(lines[1], &item) != nil || item["type"] != "transaction" ||
			item["length"] != float64(len(lines[2])) || json.Unmarshal(lines[2], &tx) != nil {
			t.Error("invalid transaction or leaked request data")
			return
		}
		mu.Lock()
		events = append(events, tx)
		mu.Unlock()
	}))
	defer server.Close()
	i, release, err := NewIntegration(settings(server.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	const pattern = "/items/{id}"
	handle := func(r *http.Request) (web.Response, error) {
		if !strings.HasPrefix(r.PathValue("id"), "canary-") {
			t.Error("missing route binding")
		}
		// Downstream rewrites must not change the recorded match.
		r.Pattern, r.Method = r.URL.Path, "canary-method"
		return web.Text(200, "ok"), nil
	}
	app, err := web.NewServer(web.Options{
		Events: event.New(), MaxJSONBytes: 256, Global: []web.Middleware{i.Middleware(false)},
		Routes: []web.Route{
			{Method: "GET", Pattern: pattern, Handle: handle},
			{Method: "POST", Pattern: pattern, Handle: handle},
			{Method: "GET", Pattern: "/orders/{id}", Handle: handle},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sampled := parent[:54] + "1"
	for _, tc := range []struct {
		method, path, trace string
		code                int
	}{
		{"GET", "/items/canary-one", sampled, 200},
		{"POST", "/items/canary-two", sampled, 200},
		{"HEAD", "/items/canary-three", sampled, 200},
		{"GET", "/items/canary-four", parent, 200},
		{"GET", "/orders/canary-order", sampled, 200},
		{"GET", "/canary-missing", sampled, 404},
		{"DELETE", "/items/canary-five", sampled, 405},
	} {
		r := httptest.NewRequest(tc.method, tc.path+"?key=canary-query", strings.NewReader("canary-body"))
		r.Pattern = "/canary-inherited" // An outer mux can leave this set even on misses.
		r.Header.Set("Traceparent", tc.trace)
		r.Header.Set("Authorization", "Bearer canary-token")
		r.Header.Set("X-Request-ID", "canary-id")
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatalf("%s %s: HTTP %d", tc.method, tc.path, w.Code)
		}
	}
	// HTTP route syntax must not relax the generic operation name policy.
	ctx := telemetry.With(t.Context(), telemetry.Meta{Traceparent: sampled})
	calls := 0
	for _, name := range []string{pattern, "orders.create"} {
		if err := i.Client.Transaction(ctx, name, func(context.Context) error {
			calls++
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if sent, dropped := i.Client.Stats(); calls != 2 || dropped != 0 || int(sent) != len(events) || len(events) != 7 {
		t.Fatalf("calls=%d sent=%d dropped=%d transactions=%d", calls, sent, dropped, len(events))
	}
	for index, match := range []struct{ method, route string }{
		{"GET", pattern}, {"POST", pattern}, {"HEAD", pattern}, {"GET", "/orders/{id}"},
	} {
		tx := events[index]
		if tx.Transaction != match.route || tx.Info["source"] != "route" || tx.Contexts.Trace["op"] != "http.server" ||
			tx.Contexts.Trace["trace_id"] != sampled[3:35] || len(tx.Request) != 1 || tx.Request["method"] != match.method {
			t.Errorf("%s transaction: %+v", match.method, tx)
		}
	}
	for _, tx := range events[4:6] {
		if tx.Transaction != "http.server" || tx.Contexts.Trace["op"] != "http.server" || tx.Request != nil || tx.Info != nil {
			t.Errorf("unexpected unmatched transaction: %+v", tx)
		}
	}
	last := events[len(events)-1]
	if last.Transaction != "orders.create" || last.Contexts.Trace["op"] != "operation" || last.Info != nil || last.Request != nil {
		t.Errorf("generic transaction changed: %+v", last)
	}
}
