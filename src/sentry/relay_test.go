package sentry

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/hyperf/hyperf-go/src/event"
	"github.com/hyperf/hyperf-go/src/telemetry"
	"github.com/hyperf/hyperf-go/src/web"
)

func TestLiveSentryRelay(t *testing.T) {
	if os.Getenv("M32_RELAY") != "1" {
		t.Skip("requires isolated Sentry Relay and a recording upstream")
	}
	integration, release, err := NewIntegration(Options{
		DSN:         "http://0123456789abcdef0123456789abcdef@127.0.0.1:18775/42",
		Environment: "test", Release: "framework.1", Capacity: 32,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	client := integration.Client
	ctx := telemetry.With(t.Context(), telemetry.Meta{Traceparent: parent[:54] + "1"})
	client.Log(ctx, slog.LevelInfo, "hf.checkout")
	client.Count(ctx, "hf.orders", 3)
	client.Gauge(ctx, "hf.depth", 12.5)
	client.Distribution(ctx, "hf.latency", 42.125)
	signals := integration.Signals
	cause := errors.New("do-not-forward")
	client.SetDiagnostics(Diagnostics{
		InAppPrefixes: []string{"github.com/hyperf/hyperf-go/src/sentry"},
		Summary: func(err error) string {
			if errors.Is(err, cause) {
				return "order declined"
			}
			return ""
		},
	})
	wrapped := WithStack(cause)
	err = client.Transaction(ctx, "orders.create", func(work context.Context) error {
		return signals.Guard(work, "http", func() error { return wrapped })
	})
	if err != wrapped {
		t.Fatal("changed business result")
	}
	if err := client.Monitor(ctx, "nightly", func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	app, err := web.New(event.New(), []web.Route{{
		Method: "GET", Pattern: "/items/{id}",
		Handle: func(*http.Request) (web.Response, error) { return web.Text(200, "ok"), nil },
	}}, []web.Middleware{integration.Middleware(false)})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/items/do-not-forward?do-not-forward", nil)
	req.Header.Set("Traceparent", parent[:54]+"1")
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if sent, dropped := client.Stats(); sent != 9 || dropped != 0 {
		t.Fatal(sent, dropped)
	}
}
