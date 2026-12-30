package rpc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/config"
	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/kernel"
	"github.com/hyperf/hf/web"
)

// Use the assembled admission gate on the provider's actual RPC listener.
func newDrainProvider(t *testing.T, handle func(context.Context, pricingQuote) (pricingResult, error)) *kernel.App {
	t.Helper()
	t.Setenv("HF_HTTP_ADDR", "127.0.0.1:0")
	t.Setenv("HF_HTTP_MAX_JSON_BYTES", "1048576")
	t.Setenv("HF_SHUTDOWN_GRACE", "2s")
	server, err := NewServer(12*time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := Register(server, pricingMethod, handle); err != nil {
		t.Fatal(err)
	}
	dispatch := func(r *http.Request) (web.Response, error) {
		body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, MaxBytes))
		if err != nil {
			return web.Response{}, err
		}
		return web.Response{
			Status:  http.StatusOK,
			Headers: http.Header{"Content-Type": {"application/json"}},
			Body:    server.RespondHTTP(r, body),
		}, nil
	}
	app, err := kernel.Build(config.New(nil), new(event.NamedDispatcher), nil, func(a *kernel.App) error {
		a.Routes = []web.Route{
			{Method: "POST", Pattern: "/", Handle: dispatch},
			{Method: "GET", Pattern: "/healthz", Handle: func(*http.Request) (web.Response, error) { return web.Text(200, "live"), nil }},
			{Method: "GET", Pattern: "/readyz", Handle: func(*http.Request) (web.Response, error) { return web.Text(200, "ready"), nil }},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})
	return app
}

func TestRPCDrain(t *testing.T) {
	started := make(chan struct{}, 2)
	canceled := make(chan error, 2)
	release := make(chan struct{})
	var calls atomic.Int32
	app := newDrainProvider(t, func(ctx context.Context, q pricingQuote) (pricingResult, error) {
		if calls.Add(1) > 2 {
			t.Error("late RPC reached the handler")
			return pricingResult{}, ErrProtocol
		}
		started <- struct{}{}
		select {
		case <-release:
			return pricingResult{q.ID, q.Amount, "A"}, nil
		case <-ctx.Done():
			canceled <- ctx.Err()
			return pricingResult{}, ctx.Err()
		}
	})
	host := httptest.NewServer(app.HTTP)
	defer host.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	check := func(method, path string, status int) {
		t.Helper()
		var body io.Reader
		if method == "POST" {
			body = strings.NewReader(`{"jsonrpc":"2.0","id":"late","method":"/pricing/quote","params":{"id":"late","amount":"1"}}`)
		}
		req, err := http.NewRequestWithContext(ctx, method, host.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := host.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != status || status == 503 && res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s: %s %v", method, path, res.Status, res.Header)
		}
	}
	client := &Client{Next: func() (string, error) { return host.URL, nil }, Transport: host.Client().Transport, Timeout: 5 * time.Second}
	start := func(call context.Context) <-chan error {
		t.Helper()
		done := make(chan error, 1)
		go func() {
			got, err := Invoke[pricingQuote, pricingResult](call, client, pricingMethod, pricingQuote{pricingOrder, pricingAmount}, false)
			if err == nil && got != (pricingResult{pricingOrder, pricingAmount, "A"}) {
				err = fmt.Errorf("unexpected quote %+v", got)
			}
			done <- err
		}()
		select {
		case <-started:
		case err := <-done:
			t.Fatal("RPC returned before admission", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return done
	}
	check("GET", "/readyz", 200)
	active := start(ctx)
	abandon, stop := context.WithCancel(ctx)
	defer stop()
	other := start(abandon)
	app.BeginDrain()
	app.BeginDrain()
	check("GET", "/readyz", 503)
	check("GET", "/healthz", 200)
	check("POST", "/", 503)

	stop()
	if err := <-other; !errors.Is(err, context.Canceled) {
		t.Fatal("client cancellation", err)
	}
	select {
	case err := <-canceled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("unexpected handler cancellation: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("handler did not observe cancellation")
	}
	close(release)
	if err := <-active; err != nil || calls.Load() != 2 {
		t.Fatal("in-flight RPC", err, calls.Load())
	}
}
