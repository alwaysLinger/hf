package kernel_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/config"
	"github.com/huangdijia/hyperf-go/src/di"
	"github.com/huangdijia/hyperf-go/src/event"
	"github.com/huangdijia/hyperf-go/src/kernel"
	"github.com/huangdijia/hyperf-go/src/web"
)

func ownedResource(release func() error) di.Provider {
	type connection struct{}
	return func(r *di.Registry) error {
		return di.ProvideResource(r, func(*di.Container) (*connection, func() error, error) {
			return &connection{}, release, nil
		})
	}
}

func TestM20StartupAbort(t *testing.T) {
	runtimeEnv(t)
	for _, stage := range []string{"bind", "boot", "start", "error", "panic"} {
		t.Run(stage, func(t *testing.T) {
			root, stop, release := errors.New("root"), errors.New("stop"), errors.New("release")
			var trace []string
			var held *kernel.App
			bind := func(a *kernel.App) error {
				held = a
				trace = append(trace, "bind")
				if stage == "bind" {
					a.RequestShutdown()
				}
				if err := a.Bus.On(kernel.Boot, 0, func(ctx context.Context, _ any) error {
					trace = append(trace, "boot")
					if stage == "boot" {
						a.RequestShutdown()
					}
					return nil
				}); err != nil {
					return err
				}
				if err := a.Lifecycle.Append(kernel.Hook{Name: "one", Start: func(context.Context) error {
					trace = append(trace, "start1")
					return nil
				}, Stop: func(context.Context) error {
					trace = append(trace, "stop1")
					panic(stop)
				}}); err != nil {
					return err
				}
				if err := a.Lifecycle.Append(kernel.Hook{Name: "two", Start: func(ctx context.Context) error {
					trace = append(trace, "start2")
					out := make(output, 1)
					if err := kernel.RunContext(ctx, a, nil, out); err == nil || len(out) != 0 {
						t.Error("listener opened before app was ready")
					}
					switch stage {
					case "panic":
						panic(root)
					case "error":
						return root
					}
					a.RequestShutdown()
					return nil
				}, Stop: func(ctx context.Context) error {
					if err := ctx.Err(); err != nil {
						t.Error("startup cancellation leaked into rollback", err)
					}
					trace = append(trace, "stop2")
					return nil
				}}); err != nil {
					return err
				}
				return a.Lifecycle.Append(kernel.Hook{Name: "unused", Stop: func(context.Context) error {
					trace = append(trace, "unused")
					return nil
				}})
			}
			var app *kernel.App
			var err error
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				app, err = kernel.Build(config.New(nil), new(event.NamedDispatcher), []di.Provider{ownedResource(func() error {
					trace = append(trace, "release")
					return release
				})}, bind)
			}()
			if app != nil || held == nil {
				t.Fatal("bad return", app, err)
			}
			want := []string{"bind"}
			if stage != "bind" {
				want = append(want, "boot")
			}
			started := stage != "bind" && stage != "boot"
			if started {
				want = append(want, "start1", "start2", "stop2", "stop1")
			}
			if stage == "panic" {
				if recovered != root {
					t.Fatalf("changed panic: %v", recovered)
				}
				err = held.Close()
			} else {
				cause := context.Canceled
				if stage == "error" {
					cause = root
				}
				if recovered != nil || !errors.Is(err, cause) {
					t.Fatalf("bad cause: %v %v", err, recovered)
				}
			}
			if !errors.Is(err, release) || errors.Is(err, stop) != started || !slices.Equal(trace, append(want, "release")) {
				t.Fatal(trace, err)
			}
			out := make(output, 1)
			if err := kernel.RunContext(t.Context(), held, nil, out); err == nil || len(out) != 0 {
				t.Error("partially built app started listening")
			}
		})
	}
	t.Log("M20 startup: 5 abort paths, reverse rollback, panic identity and cleanup causes retained")
}

func TestM20StopDuringStartup(t *testing.T) {
	runtimeEnv(t)
	ready := make(chan *kernel.App, 1)
	done := make(chan error, 1)
	var active, stops atomic.Int32
	go func() {
		app, err := kernel.Build(config.New(nil), new(event.NamedDispatcher), nil, func(a *kernel.App) error {
			return a.Lifecycle.Append(kernel.Hook{Name: "blocked", Start: func(ctx context.Context) error {
				active.Add(1)
				defer active.Add(-1)
				ready <- a
				<-ctx.Done()
				return ctx.Err()
			}, Stop: func(ctx context.Context) error {
				stops.Add(1)
				if active.Load() != 0 {
					return errors.New("stop raced start")
				}
				return ctx.Err()
			}})
		})
		if app != nil {
			err = errors.New("shutdown returned live app")
		}
		done <- err
	}()
	var a *kernel.App
	select {
	case a = <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("start timeout")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := a.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || stops.Load() != 1 {
			t.Fatal(err, stops.Load())
		}
	case <-ctx.Done():
		t.Fatal("build blocked after cleanup")
	}
	t.Log("M20 startup: external shutdown canceled startup before one stop")
}

func TestM20HTTPShutdown(t *testing.T) {
	runtimeEnv(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	entered, finish := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(finish) })
	defer unblock()
	var stopped, released atomic.Int32
	stopErr := errors.New("stop")
	releaseErr := errors.New("release")
	app, err := kernel.Build(config.New(nil), new(event.NamedDispatcher), []di.Provider{ownedResource(func() error {
		released.Add(1)
		return releaseErr
	})}, func(a *kernel.App) error {
		a.Routes = []web.Route{{Method: "GET", Pattern: "/hold", Handle: func(r *http.Request) (web.Response, error) {
			close(entered)
			select {
			case <-finish:
				if released.Load() != 0 || stopped.Load() != 0 || r.Context().Err() != nil {
					return web.Text(500, "released early"), nil
				}
				return web.Text(200, "ok"), nil
			case <-r.Context().Done():
				return web.Text(500, "canceled"), nil
			}
		}}}
		return a.Lifecycle.Append(kernel.Hook{Name: "shutdown", Stop: func(context.Context) error { stopped.Add(1); return stopErr }})
	})
	if err != nil {
		t.Fatal(err)
	}
	ready := make(output, 1)
	run := make(chan error, 1)
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	go func() { run <- kernel.RunContext(runCtx, app, nil, ready) }()
	var addr string
	select {
	case line := <-ready:
		addr = strings.TrimSpace(strings.TrimPrefix(line, "LISTEN "))
	case e := <-run:
		t.Fatal("early exit", e)
	case <-ctx.Done():
		t.Fatal("listen timeout")
	}
	if err := kernel.RunContext(ctx, app, nil, io.Discard); err == nil || app.Draining() {
		t.Fatal("second run stole ownership", err)
	}
	reply := make(chan error, 1)
	go func() {
		client := &http.Client{Timeout: 6 * time.Second}
		defer client.CloseIdleConnections()
		res, err := client.Get("http://" + addr + "/hold")
		if err == nil {
			defer res.Body.Close()
			b, e := io.ReadAll(res.Body)
			if e != nil || res.StatusCode != 200 || string(b) != "ok" {
				err = errors.New("inflight request failed")
			}
		}
		reply <- err
	}()
	select {
	case <-entered:
	case e := <-reply:
		t.Fatal("early reply", e)
	case <-ctx.Done():
		t.Fatal("request timeout")
	}
	expired, expire := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer expire()
	if err := app.Shutdown(expired); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("wait deadline", err)
	}
	stop()
	results := make(chan error, 32)
	for range cap(results) {
		go func() { results <- app.Close() }()
	}
	w := httptest.NewRecorder()
	app.HTTP.ServeHTTP(w, httptest.NewRequest("GET", "/hold", nil))
	if w.Code != 503 || released.Load() != 0 || stopped.Load() != 0 || !app.Draining() {
		t.Fatal("admission gate or resource lifetime failed")
	}
	unblock()
	check := func(ch <-chan error, wantFailure bool) {
		t.Helper()
		select {
		case e := <-ch:
			if wantFailure && (!errors.Is(e, stopErr) || !errors.Is(e, releaseErr)) || !wantFailure && e != nil {
				t.Fatal("unexpected result", e)
			}
		case <-ctx.Done():
			t.Fatal("shutdown timeout")
		}
	}
	check(reply, false)
	check(run, true)
	for range cap(results) {
		check(results, true)
	}
	if stopped.Load() != 1 || released.Load() != 1 || !errors.Is(app.Shutdown(expired), releaseErr) {
		t.Fatal(stopped.Load(), released.Load())
	}
	t.Log("M20 HTTP: wait timeout, inflight 200, late 503, 32 closes, one stop and one release")
}

func TestM20CommandShutdown(t *testing.T) {
	runtimeEnv(t)
	for _, mode := range []string{"call", "direct", "run"} {
		t.Run(mode, func(t *testing.T) {
			var released atomic.Bool
			app, err := kernel.Build(config.New(nil), new(event.NamedDispatcher), []di.Provider{ownedResource(func() error { released.Store(true); return nil })}, func(a *kernel.App) error {
				a.Commands["stop"] = func(ctx context.Context, _ []string) (string, error) {
					a.RequestShutdown()
					if released.Load() {
						return "", errors.New("command lost dependency")
					}
					return "", ctx.Err()
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if app.Shutdown(nil) == nil || app.Draining() {
				t.Fatal("invalid context started shutdown")
			}
			switch mode {
			case "call":
				_, err = app.Call(t.Context(), "stop")
			case "direct":
				_, err = app.Commands["stop"](t.Context(), nil)
			case "run":
				err = kernel.RunContext(t.Context(), app, []string{"stop"}, io.Discard)
			}
			if !errors.Is(err, context.Canceled) || app.Close() != nil || !released.Load() {
				t.Fatal(err)
			}
			if _, err = app.Commands["stop"](t.Context(), nil); err == nil || errors.Is(err, context.Canceled) {
				t.Fatal("late command invoked", err)
			}
		})
	}
	t.Log("M20 commands: call, direct and run canceled inside callback and released after return")
}

func TestM20StartupContextLifetime(t *testing.T) {
	runtimeEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	released := false
	var acquired struct{}
	provider := func(r *di.Registry) error {
		return di.ProvideResource(r, func(*di.Container) (*struct{}, func() error, error) {
			cancel()
			return &acquired, func() error { released = true; return nil }, nil
		})
	}
	app, err := kernel.BuildContext(ctx, config.New(nil), new(event.NamedDispatcher), []di.Provider{provider}, func(*kernel.App) error {
		t.Error("canceled DI proceeded to binding")
		return nil
	})
	if !errors.Is(err, context.Canceled) || app != nil || !released {
		t.Fatal(app, err, released)
	}

	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	var stopped atomic.Bool
	app, err = kernel.BuildContext(ctx, config.New(nil), new(event.NamedDispatcher), nil, func(a *kernel.App) error {
		a.Routes = []web.Route{{Method: "GET", Pattern: "/stop", Handle: func(r *http.Request) (web.Response, error) {
			a.RequestShutdown()
			if stopped.Load() || r.Context().Err() != nil {
				return web.Text(500, "released early"), nil
			}
			return web.Text(200, "ok"), nil
		}}}
		return a.Lifecycle.Append(kernel.Hook{Name: "stop", Stop: func(context.Context) error {
			a.RequestShutdown()
			stopped.Store(true)
			return nil
		}})
	})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	w := httptest.NewRecorder()
	app.HTTP.ServeHTTP(w, httptest.NewRequest("GET", "/stop", nil))
	if err := app.Close(); err != nil || !stopped.Load() || w.Code != 200 {
		t.Fatal(w.Code, stopped.Load(), err)
	}
	t.Log("M20 startup: cancellation before binding released DI, cancellation after build left HTTP usable")
}
