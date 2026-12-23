package web

import (
	"context"
	"errors"
	"github.com/huangdijia/hyperf-go/src/event"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func defaultText(r *http.Request) (Response, error) { return Text(200, r.PathValue("word")), nil }

func TestRoutes(t *testing.T) {
	static := func(*http.Request) (Response, error) { return Text(201, "static"), nil }
	app, err := New(event.New(), []Route{
		{Method: "GET", Pattern: "/a/{word}", Handle: defaultText},
		{Method: "GET", Pattern: "/a/static", Handle: static},
		{Method: "HEAD", Pattern: "/a/static", Handle: func(*http.Request) (Response, error) { return Text(202, "hidden"), nil }},
		{Method: "POST", Pattern: "/a/{word}", Handle: defaultText},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		m, p string
		code int
		body string
	}{
		{"GET", "/a/static", 201, "static"}, {"GET", "/a/%2F", 200, "%2F"}, {"GET", "/a/q?foo=z", 200, "q"},
		{"HEAD", "/a/q", 200, ""}, {"HEAD", "/a/static", 202, ""}, {"GET", "/a/", 404, "Not Found"},
		{"PUT", "/a/1", 405, "Allow: GET, POST"}, {"GET", "/a/1/", 404, "Not Found"},
	} {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(tc.m, tc.p, nil))
		if w.Code != tc.code || w.Body.String() != tc.body {
			t.Fatalf("%+v got %d %q", tc, w.Code, w.Body.String())
		}
	}
}
func TestInvalidShape(t *testing.T) {
	check := func(rs ...Route) {
		if _, err := New(event.New(), rs, nil); err == nil {
			t.Errorf("accepted %v", rs)
		}
	}
	if _, err := New(nil, nil, nil); err == nil {
		t.Error("nil dispatcher")
	}
	for _, s := range []string{"a", "/{}", "/{x}/{x}", "/x{x}", "/{bad:name}"} {
		check(Route{"GET", s, defaultText, nil})
	}
	check(Route{"GET", "/{one}", defaultText, nil}, Route{"GET", "/{two}", defaultText, nil})
	check(Route{"GET", "/a", defaultText, []Middleware{nil}})
	check(Route{"GET", "/a", defaultText, []Middleware{func(Handler) Handler { return nil }}})
	if _, err := New(event.New(), nil, nil, nil); err == nil {
		t.Error("nil exception")
	}
}
func TestRecoveryAndOrderedExceptionHandlers(t *testing.T) {
	for _, tc := range []string{"panic", "invalid", "error", "received"} {
		d := event.New()
		var log strings.Builder
		if tc == "received" {
			_ = d.On(Received, 0, func(context.Context, any) error { return errors.New("reject") })
		}
		for _, n := range []string{Handled, Terminated} {
			_ = d.On(n, 0, func(_ context.Context, p any) error {
				if p.(*RequestEvent).Err == nil {
					t.Error("lost original error")
				}
				log.WriteString(n)
				return nil
			})
		}
		handle := func(*http.Request) (Response, error) {
			switch tc {
			case "panic":
				panic("sensitive value")
			case "invalid":
				return Response{}, nil
			case "received":
				t.Fatal("unreachable")
			}
			return Response{}, errors.New("reject")
		}
		app, err := New(d, []Route{{"GET", "/", handle, nil}}, nil,
			func(*http.Request, error) (Response, bool) { return Response{}, false },
			func(_ *http.Request, e error) (Response, bool) { return Text(422, "invalid"), e.Error() == "reject" })
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		want := 500
		if tc == "error" || tc == "received" {
			want = 422
		}
		if w.Code != want || strings.Contains(w.Body.String(), "sensitive") || log.String() != Handled+Terminated {
			t.Fatalf("%s %d %v", tc, w.Code, log.String())
		}
	}
}
