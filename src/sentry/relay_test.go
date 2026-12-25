package sentry

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"

	"github.com/hyperf/hyperf-go/src/telemetry"
)

func TestLiveSentryRelay(t *testing.T) {
	if os.Getenv("M32_RELAY") != "1" {
		t.Skip("requires isolated Sentry Relay and a recording upstream")
	}
	client, err := New("http://0123456789abcdef0123456789abcdef@127.0.0.1:18775/42", "test", "framework.1", 32)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Shutdown(t.Context())
	ctx := telemetry.With(t.Context(), telemetry.Meta{Traceparent: parent[:54] + "1"})
	client.Log(ctx, slog.LevelInfo, "hf.checkout")
	client.Count(ctx, "hf.orders", 3)
	client.Gauge(ctx, "hf.depth", 12.5)
	client.Distribution(ctx, "hf.latency", 42.125)
	signals := telemetry.NewReportingSignals(nil, client.Capture)
	cause := errors.New("do-not-forward")
	err = client.Transaction(ctx, "orders.create", func(work context.Context) error {
		return signals.Guard(work, "http", func() error { return cause })
	})
	if err != cause {
		t.Fatal("changed business result")
	}
	if err := client.Monitor(ctx, "nightly", func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := client.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if sent, dropped := client.Stats(); sent != 8 || dropped != 0 {
		t.Fatal(sent, dropped)
	}
}
