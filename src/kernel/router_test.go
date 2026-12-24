package kernel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/huangdijia/hyperf-go/src/config"
	"github.com/huangdijia/hyperf-go/src/di"
	"github.com/huangdijia/hyperf-go/src/event"
	"github.com/huangdijia/hyperf-go/src/web"
)

func TestRouterProvider(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		bus, _ := event.NewNamed(nil)
		closed, calls := 0, 0
		global := func(next web.Handler) web.Handler {
			return func(r *http.Request) (web.Response, error) { calls++; return next(r) }
		}
		handler := func(r *http.Request) (web.Response, error) { return web.Text(200, r.Pattern), nil }
		provider := func(r *di.Registry) error {
			return di.Provide(r, func(c *di.Container) (*web.Router, error) {
				if err := c.Own(func() error { closed++; return nil }); err != nil {
					return nil, err
				}
				return web.NewRouter([]web.Middleware{global}, web.NamedRoute{Name: "get", Route: web.Route{Method: "GET", Pattern: "/items/{id}", Handle: handler}})
			})
		}
		app, err := Build(config.New(nil), bus, []di.Provider{provider}, func(a *App) error {
			path := "/health"
			if conflict {
				path = "/items/admin"
			}
			a.Routes = []web.Route{{Method: "GET", Pattern: path, Handle: handler}}
			a.Commands["ok"] = func(context.Context, []string) (string, error) { return "ok", nil }
			return nil
		})
		if conflict {
			if err == nil || app != nil || closed != 1 {
				t.Fatal("overlap did not abort and release", err, closed)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(app.Routes) != 2 {
			t.Fatal(app.Routes)
		}
		for path, code := range map[string]int{"/health": 200, "/items/7": 200, "/other": 404} {
			rr := httptest.NewRecorder()
			app.HTTP.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
			if rr.Code != code {
				t.Fatal(path, rr)
			}
		}
		if got, err := app.Call(t.Context(), "ok"); got != "ok" || err != nil || calls != 3 {
			t.Fatal(got, err, calls)
		}
		if err := app.Close(); err != nil || closed != 1 {
			t.Fatal(err, closed)
		}
	}
}
