package kernel_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/config"
	"github.com/huangdijia/hyperf-go/src/event"
	"github.com/huangdijia/hyperf-go/src/kernel"
	"github.com/huangdijia/hyperf-go/src/web"
)

func TestM18DrainAdmission(t *testing.T) {
	runtimeEnv(t)
	started, finish := make(chan struct{}), make(chan struct{})
	var readyCalls, stopped atomic.Int32
	build := func() *kernel.App {
		a, err := kernel.Build(config.New(nil), new(event.NamedDispatcher), nil, func(a *kernel.App) error {
			a.Routes = []web.Route{
				{Method: "GET", Pattern: "/healthz", Handle: func(*http.Request) (web.Response, error) { return web.Text(202, "live"), nil }},
				{Method: "GET", Pattern: "/readyz", Handle: func(*http.Request) (web.Response, error) {
					readyCalls.Add(1)
					return web.Text(200, "ready"), nil
				}},
				{Method: "GET", Pattern: "/hold", Handle: func(r *http.Request) (web.Response, error) {
					close(started)
					select {
					case <-finish:
						return web.Text(200, "finished"), nil
					case <-r.Context().Done():
						return web.Response{}, r.Context().Err()
					}
				}},
			}
			a.Commands["probe"] = func(context.Context, []string) (string, error) { return "running", nil }
			return a.Lifecycle.Append(kernel.Hook{Name: "stop", Stop: func(context.Context) error {
				if !a.Draining() {
					t.Error("stop hook did not observe draining")
				}
				stopped.Add(1)
				return nil
			}})
		})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	app := build()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	release := sync.OnceFunc(func() { close(finish) })
	defer release()
	addr := make(output, 1)
	done := make(chan error, 1)
	go func() { done <- kernel.RunContext(ctx, app, nil, addr) }()
	var base string
	select {
	case line := <-addr:
		base = "http://" + strings.TrimSpace(strings.TrimPrefix(line, "LISTEN "))
	case err := <-done:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("server startup timeout")
	}
	client := http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	check := func(method, path string, status int, body string) {
		req, err := http.NewRequestWithContext(ctx, method, base+path, nil)
		if err != nil {
			t.Error(err)
			return
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status || string(raw) != body {
			t.Errorf("%s %s: %d %q %v", method, path, resp.StatusCode, raw, err)
		}
		if status == 503 && resp.Header.Get("Cache-Control") != "no-store" {
			t.Error("cacheable rejection")
		}
	}
	check("GET", "/readyz", 200, "ready")
	var active sync.WaitGroup
	active.Go(func() { check("GET", "/hold", 200, "finished") })
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("request was not admitted")
	}
	var signals sync.WaitGroup
	for range 32 {
		signals.Go(app.BeginDrain)
	}
	signals.Wait()
	check("GET", "/readyz", 503, "shutting down\n")
	check("GET", "/hold", 503, "shutting down\n")
	check("GET", "/healthz", 202, "live")
	check("HEAD", "/healthz", 202, "")
	check("POST", "/healthz", 503, "shutting down\n")
	if !app.Draining() || readyCalls.Load() != 1 || stopped.Load() != 0 {
		t.Error("unexpected admission or premature shutdown")
	}
	if got, err := app.Call(ctx, "probe"); err != nil || got != "running" {
		t.Error(got, err)
	}
	release()
	active.Wait()
	cancel()
	select {
	case err := <-done:
		if err != nil || stopped.Load() != 1 {
			t.Fatal("shutdown", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown timeout")
	}
	probe := func(a *kernel.App, path string, status int) {
		w := httptest.NewRecorder()
		a.HTTP.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != status {
			t.Fatalf("%s status=%d", path, w.Code)
		}
	}
	probe(app, "/healthz", 503)
	fresh := build()
	defer fresh.Close()
	probe(fresh, "/readyz", 200)
	t.Log("32 drain signals; readiness and new calls rejected, liveness retained, active request completed, fresh app ready")
}

func TestM18DrainDynamicRoutes(t *testing.T) {
	runtimeEnv(t)
	for _, method := range []string{"GET", "HEAD"} {
		handler := func(*http.Request) (web.Response, error) { return web.Text(201, "business"), nil }
		app, err := kernel.Build(config.New(nil), new(event.NamedDispatcher), nil, func(a *kernel.App) error {
			a.Routes = []web.Route{{Method: method, Pattern: "/{slug}", Handle: handler}}
			if method == "HEAD" {
				a.Routes = append(a.Routes, web.Route{Method: "GET", Pattern: "/healthz", Handle: handler})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer app.Close()
		for _, status := range []int{201, 503} {
			w := httptest.NewRecorder()
			app.HTTP.ServeHTTP(w, httptest.NewRequest(method, "/healthz", nil))
			if w.Code != status {
				t.Fatal(method, w.Code)
			}
			app.BeginDrain()
		}
	}
	t.Log("wildcard routes cannot bypass drain via health path")
}
