package kernel_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/huangdijia/hyperf-go/src/config"
	"github.com/huangdijia/hyperf-go/src/di"
	"github.com/huangdijia/hyperf-go/src/event"
	"github.com/huangdijia/hyperf-go/src/kernel"
	"github.com/huangdijia/hyperf-go/src/web"
)

func TestM15ScopeHTTP(t *testing.T) {
	runtimeEnv(t)
	type record struct {
		path  string
		order string
	}
	var created, closed atomic.Int32
	service := di.NewScoped(func(ctx context.Context) (*record, func() error, error) {
		created.Add(1)
		value := new(record)
		return value, func() error {
			closed.Add(1)
			if value.order != "RHT" || ctx.Err() == nil {
				t.Errorf("cleanup %q, %v", value.order, ctx.Err())
			}
			return nil
		}, nil
	})
	bus, _ := event.NewNamed(nil)
	app, err := kernel.Build(config.New(nil), bus, nil, func(a *kernel.App) error {
		for eventName, mark := range map[string]string{web.Received: "R", web.Handled: "H", web.Terminated: "T"} {
			if err := bus.On(eventName, 0, func(ctx context.Context, payload any) error {
				v, err := service.Get(ctx)
				if err != nil {
					return err
				}
				path := payload.(*web.RequestEvent).Request.URL.Path
				if mark == "R" {
					v.path = path
				} else if path != v.path {
					t.Error("listener lost scope")
				}
				v.order += mark
				return nil
			}); err != nil {
				return err
			}
		}
		a.Routes = []web.Route{{Method: "GET", Pattern: "/{id}", Handle: func(r *http.Request) (web.Response, error) {
			v, err := service.Get(r.Context())
			if err != nil {
				return web.Response{}, err
			}
			if r.PathValue("id") == "panic" {
				panic("handler")
			}
			return web.Text(200, v.path), nil
		}}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() {
			rr := httptest.NewRecorder()
			path := "/" + strconv.Itoa(i)
			app.HTTP.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
			if rr.Code != 200 || rr.Body.String() != path {
				t.Error(rr.Code, rr.Body)
			}
		})
	}
	wg.Wait()
	rr := httptest.NewRecorder()
	app.HTTP.ServeHTTP(rr, httptest.NewRequest("GET", "/panic", nil))
	if rr.Code != 500 || created.Load() != 33 || closed.Load() != 33 {
		t.Fatal(rr.Code, created.Load(), closed.Load())
	}
	t.Log("32 concurrent requests and a panic: listeners and handler shared one scope through Terminated")
}

func TestM15ScopeCommand(t *testing.T) {
	runtimeEnv(t)
	business, cleanup := errors.New("command failure"), errors.New("close failure")
	builds, releases := 0, 0
	service := di.NewScoped(func(context.Context) (int, func() error, error) {
		builds++
		return builds, func() error { releases++; return cleanup }, nil
	})
	bus, _ := event.NewNamed(nil)
	app, err := kernel.Build(config.New(nil), bus, nil, func(a *kernel.App) error {
		a.Commands["once"] = func(ctx context.Context, args []string) (string, error) {
			v, e := service.Get(ctx)
			if e != nil {
				return "", e
			}
			if len(args) > 0 {
				panic("crash")
			}
			return fmt.Sprint(v), business
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	ctx, parent := di.WithScope(t.Context())
	defer parent.Close()
	for i, call := range []func() (string, error){
		func() (string, error) { return app.Call(ctx, "once") },
		func() (string, error) { return app.Commands["once"](ctx, nil) },
	} {
		if got, e := call(); got != strconv.Itoa(i+1) || !errors.Is(e, business) || !errors.Is(e, cleanup) || releases != i+1 {
			t.Fatal(got, e, releases)
		}
	}
	defer func() {
		if recover() != "crash" || releases != 3 || ctx.Err() != nil {
			t.Fatal("panic cleanup", releases, ctx.Err())
		}
		t.Log("App.Call, direct command and panic each released an isolated scope")
	}()
	_, _ = app.Call(ctx, "once", "panic")
}
