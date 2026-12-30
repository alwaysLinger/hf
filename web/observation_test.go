package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/hyperf/hf/event"
)

type observerWrapper struct {
	*event.Dispatcher
	seen []string
}

func (w *observerWrapper) Dispatch(ctx context.Context, name string, value any) error {
	w.seen = append(w.seen, name)
	return w.Dispatcher.Dispatch(ctx, name, value)
}

type failedResponse struct{ *httptest.ResponseRecorder }

func (failedResponse) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestResponseSnapshots(t *testing.T) {
	for _, wrapper := range []bool{false, true} {
		d := &observerWrapper{Dispatcher: event.New()}
		var bus Events = d.Dispatcher
		if wrapper {
			bus = d
		}
		var seen []string
		for _, name := range []string{Handled, Terminated} {
			if err := d.On(name, 0, func(_ context.Context, v any) error {
				e := v.(*RequestEvent)
				if string(e.Response.Body) != "tea" || e.Response.Headers.Get("X-Item") != "tea" {
					t.Error("snapshot was modified", name)
				}
				if errors.Is(e.Err, io.ErrClosedPipe) != (name == Terminated) {
					t.Error(name, e.Err)
				}
				e.Response.Body[0] = 'x'
				e.Response.Headers.Set("X-Item", "changed")
				seen = append(seen, name)
				return errors.New("observer failure")
			}); err != nil {
				t.Fatal(err)
			}
		}
		res := Text(200, "tea")
		res.Headers.Set("X-Item", "tea")
		app := mustServer(t, Options{Events: bus, MaxJSONBytes: 64, Routes: []Route{{Method: "GET", Pattern: "/", Handle: func(*http.Request) (Response, error) { return res, nil }}}})
		w := failedResponse{httptest.NewRecorder()}
		app.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if string(res.Body) != "tea" || w.Header().Get("X-Item") != "tea" || !slices.Equal(seen, []string{Handled, Terminated}) {
			t.Fatal(seen, res, w.Header())
		}
		if wrapper && !slices.Equal(d.seen, []string{Received, Handled, Terminated}) {
			t.Fatal("bypassed adapter", d.seen)
		}
	}
}

func TestRouteLookupParity(t *testing.T) {
	handle := func(r *http.Request) (Response, error) { return Text(200, r.Pattern+"|"+r.PathValue("id")), nil }
	for _, strict := range []bool{false, true} {
		for _, mixed := range []bool{false, true} {
			var routes []Route
			for _, p := range []string{"/a/x", "/a/a%2Fb", "/a/", "/healthz"} {
				for _, method := range []string{"PUT", "GET", "POST"} {
					routes = append(routes, Route{Method: method, Pattern: p, Handle: handle})
				}
			}
			routes = append(routes, Route{Method: "HEAD", Pattern: "/a/x", Handle: func(*http.Request) (Response, error) { return Text(202, ""), nil }})
			if mixed {
				routes = append(routes, Route{Method: "GET", Pattern: "/a/{id}", Handle: handle})
			}
			buildList := func(large bool) *App {
				items := slices.Clone(routes)
				if large {
					for j := range 128 {
						items = append(items, Route{Method: "GET", Pattern: fmt.Sprintf("/other/%d", j), Handle: handle})
					}
				}
				opts := Options{Events: event.New(), Routes: items}
				if strict {
					opts.MaxJSONBytes = 1024
				}
				app, err := build(opts)
				if err != nil {
					t.Fatal(err)
				}
				return app
			}
			small, big := buildList(false), buildList(true)
			for _, path := range []string{"/a/x", "/a/y", "/a/a%2Fb", "/a/a%2fb", "/a/", "/a", "/healthz", "/none"} {
				for _, method := range []string{"GET", "HEAD", "PUT", "POST", "DELETE"} {
					run := func(a *App) string {
						w := httptest.NewRecorder()
						a.ServeHTTP(w, httptest.NewRequest(method, path, nil))
						return fmt.Sprintf("%d %s %s", w.Code, w.Header().Get("Allow"), w.Body.String())
					}
					if x, y := run(small), run(big); x != y {
						t.Errorf("strict=%t mixed=%t %s %s: %q != %q", strict, mixed, method, path, x, y)
					}
				}
			}
		}
	}
}
