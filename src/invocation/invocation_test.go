package invocation_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/config"
	"github.com/huangdijia/hyperf-go/src/contextx"
	"github.com/huangdijia/hyperf-go/src/di"
	"github.com/huangdijia/hyperf-go/src/event"
	"github.com/huangdijia/hyperf-go/src/invocation"
	"github.com/huangdijia/hyperf-go/src/kernel"
	"github.com/huangdijia/hyperf-go/src/queue"
	"github.com/huangdijia/hyperf-go/src/rpc"
	"github.com/huangdijia/hyperf-go/src/telemetry"
	"github.com/huangdijia/hyperf-go/src/web"
)

func TestM17InvocationLifetime(t *testing.T) {
	if _, ok := invocation.Current(t.Context()); ok {
		t.Fatal("unexpected invocation outside an entry point")
	}
	root := contextx.New(t.Context())
	if err := contextx.Set(root, "value", "parent"); err != nil {
		t.Fatal(err)
	}
	business, cleanup := errors.New("business"), errors.New("cleanup")
	var created, closed atomic.Int32
	service := di.NewScoped(func(ctx context.Context) (int32, func() error, error) {
		return created.Add(1), func() error {
			if ctx.Err() == nil {
				t.Error("cleanup before cancellation")
			}
			closed.Add(1)
			return cleanup
		}, nil
	})
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() {
			var retained context.Context
			value, err := invocation.Run(root, invocation.Command, "run", func(ctx context.Context) (int, error) {
				retained = ctx
				if contextx.Has(ctx, "value") || contextx.Set(ctx, "value", i) != nil {
					t.Error("leaked parent values")
				}
				a, e1 := service.Get(ctx)
				b, e2 := service.Get(ctx)
				if e1 != nil || e2 != nil || a != b {
					t.Error("scope sharing", a, b, e1, e2)
				}
				return contextx.Get(ctx, "value", -1).(int), business
			})
			if value != i || !errors.Is(err, business) || !errors.Is(err, cleanup) {
				t.Error(value, err)
			}
			if _, err := service.Get(retained); !errors.Is(err, di.ErrScopeClosed) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if created.Load() != 32 || closed.Load() != 32 || contextx.Get(root, "value", nil) != "parent" {
		t.Fatal(created.Load(), closed.Load())
	}

	parent, cancel := context.WithCancel(root)
	ctx, scope := invocation.Begin(parent, invocation.Job, "cancel")
	if _, err := service.Get(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal(ctx.Err())
	}
	for range 8 {
		wg.Go(func() {
			if !errors.Is(scope.Close(), cleanup) {
				t.Error("lost cleanup error")
			}
		})
	}
	wg.Wait()
	if closed.Load() != 33 || root.Err() != nil {
		t.Fatal(closed.Load(), root.Err())
	}
	t.Log("32 independent invocations, joined errors, cancellation and exactly one release per scope")
}

const request = `{"jsonrpc":"2.0","id":"call","method":"/echo","params":{}}`

func TestM17InvocationBoundaries(t *testing.T) {
	t.Setenv("HF_HTTP_ADDR", "127.0.0.1:0")
	t.Setenv("HF_SHUTDOWN_GRACE", "2s")
	t.Setenv("HF_HTTP_MAX_JSON_BYTES", "65536")
	root, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	const trace = "00-1234567890abcdef1234567890abcdef-0123456789abcdef-01"
	ctx := telemetry.With(root, telemetry.Meta{Traceparent: trace, RequestID: "parent-id"})
	dl, _ := root.Deadline()
	var releases []invocation.Kind
	service := di.NewScoped(func(ctx context.Context) (invocation.Info, func() error, error) {
		info, ok := invocation.Current(ctx)
		if !ok {
			t.Fatal("boundaries must label constructors")
		}
		return info, func() error {
			if ctx.Err() == nil {
				t.Error("scope not canceled")
			}
			releases = append(releases, info.Kind)
			return nil
		}, nil
	})
	check := func(ctx context.Context, kind invocation.Kind, name string, fresh bool) {
		t.Helper()
		got, err := service.Get(ctx)
		if err != nil || got.Kind != kind || got.Name != name || ctx.Err() != nil {
			t.Fatal(got, kind, name, err)
		}
		if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(dl) {
			t.Fatal("deadline lost")
		}
		meta := telemetry.Current(ctx)
		if meta.RequestID != "parent-id" || !strings.HasPrefix(meta.Traceparent, trace[:36]) {
			t.Fatal("correlation lost", meta)
		}
		if fresh {
			if contextx.Has(ctx, "kind") || contextx.Set(ctx, "kind", kind) != nil {
				t.Fatal("context leaked", kind)
			}
		} else if contextx.Get(ctx, "kind", nil) != kind {
			t.Fatal("parent overwritten", kind)
		}
	}
	attempts := 0
	var reg queue.Registry
	if err := queue.Register(&reg, "audit", func(child context.Context, id string, input string) error {
		check(child, invocation.Job, "audit", true)
		attempts++
		if attempts == 1 {
			panic("first attempt")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	worker, err := queue.NewWorker(&reg, queue.Policy{Attempts: 2})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := queue.NewMessage("job-id", "audit", "payload")
	if err != nil {
		t.Fatal(err)
	}
	server, err := rpc.NewServer(time.Minute, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = server.Handle("/echo", func(child context.Context, p json.RawMessage) (any, error) {
		check(child, invocation.RPC, "/echo", true)
		err := worker.Handle(child, msg)
		check(child, invocation.RPC, "/echo", false)
		return "ok", err
	}); err != nil {
		t.Fatal(err)
	}
	bus, _ := event.NewNamed(nil)
	app, err := kernel.Build(config.New(nil), bus, nil, func(a *kernel.App) error {
		a.Commands["publish"] = func(child context.Context, args []string) (string, error) {
			check(child, invocation.Command, "publish", true)
			reply := server.Dispatch(child, []byte(request))
			if reply.Failure != nil {
				return "", reply.Failure
			}
			check(child, invocation.Command, "publish", false)
			return string(reply.Result), nil
		}
		for _, phase := range []string{web.Received, web.Handled, web.Terminated} {
			if err := bus.On(phase, 0, func(child context.Context, _ any) error {
				check(child, invocation.HTTP, "GET", phase == web.Received)
				return nil
			}); err != nil {
				return err
			}
		}
		a.Routes = []web.Route{{Method: "GET", Pattern: "/run", Handle: func(r *http.Request) (web.Response, error) {
			check(r.Context(), invocation.HTTP, "GET", false)
			out, err := a.Call(r.Context(), "publish")
			check(r.Context(), invocation.HTTP, "GET", false)
			return web.Text(200, out), err
		}}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	w := httptest.NewRecorder()
	app.HTTP.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", "/run", nil))
	if w.Code != 200 || w.Body.String() != `"ok"` || attempts != 2 || ctx.Err() != nil ||
		!slices.Equal(releases, []invocation.Kind{invocation.Job, invocation.Job, invocation.RPC, invocation.Command, invocation.HTTP}) {
		t.Fatal(w.Code, w.Body.String(), attempts, releases)
	}
	t.Log("HTTP -> command -> RPC -> two job attempts, trace and deadline preserved, scopes closed in reverse order")
}

func TestM17InvocationRPCFailure(t *testing.T) {
	calls, releases := 0, 0
	rec := telemetry.NewRecorder()
	server, err := rpc.NewServer(time.Second, rec)
	if err != nil {
		t.Fatal(err)
	}
	service := di.NewScoped(func(context.Context) (int, func() error, error) {
		calls++
		return calls, func() error { releases++; return errors.New("private cleanup") }, nil
	})
	err = server.Handle("/echo", func(ctx context.Context, _ json.RawMessage) (any, error) {
		n, err := service.Get(ctx)
		if err != nil {
			return nil, err
		}
		switch n {
		case 1:
			return "private result", nil
		case 2:
			panic("private panic")
		default:
			return nil, &rpc.Error{Code: 409, Message: "conflict"}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, code := range []int{rpc.InternalError, rpc.InternalError, 409} {
		got := server.Respond(t.Context(), []byte(request))
		var reply rpc.Reply
		if json.Unmarshal(got, &reply) != nil || reply.Failure == nil || reply.Failure.Code != code ||
			strings.Contains(string(got), "private") || reply.Result != nil || releases != i+1 {
			t.Fatal(string(got), releases)
		}
	}
	if rec.Snapshot().Errors != 3 {
		t.Fatal("RPC failure not recorded")
	}
	t.Log("RPC cleanup errors and panic redacted, explicit business code preserved")
}

func TestM17InvocationJobCleanup(t *testing.T) {
	var reg queue.Registry
	attempts, closed := 0, 0
	first := errors.New("transient")
	service := di.NewScoped(func(context.Context) (int, func() error, error) {
		attempts++
		return attempts, func() error { closed++; return queue.ErrPermanent }, nil
	})
	if err := reg.Handle("audit", func(ctx context.Context, m queue.Message) error {
		n, err := service.Get(ctx)
		if err != nil {
			return err
		}
		if n < 3 {
			return first
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	msg, err := queue.NewMessage("id", "audit", "x")
	if err != nil {
		t.Fatal(err)
	}
	once, err := queue.NewWorker(&reg, queue.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	if err = once.Handle(t.Context(), msg); !errors.Is(err, first) || !errors.Is(err, queue.ErrPermanent) {
		t.Fatal(err)
	}
	worker, err := queue.NewWorker(&reg, queue.Policy{Attempts: 3})
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.Handle(t.Context(), msg); err != nil || attempts != 3 || closed != 3 {
		t.Fatal(err, attempts, closed)
	}
	t.Log("job cleanup cannot suppress a retry or repeat a successful side effect")
}
