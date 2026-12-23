package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/event"
)

func mustServer(t *testing.T, opts Options) *App {
	t.Helper()
	app, err := NewServer(opts)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func TestGroupedRoutes(t *testing.T) {
	around := func(name string) Middleware {
		return func(next Handler) Handler {
			return func(r *http.Request) (Response, error) {
				res, err := next(r)
				if err == nil {
					res.Headers.Add("Layer", name)
				}
				return res, err
			}
		}
	}
	show := func(r *http.Request) (Response, error) {
		return Text(200, r.Pattern+"|"+r.PathValue("id")+"|"+r.PathValue("tail")), nil
	}
	route := func(method, pattern string) Route {
		return Route{method, pattern, show, []Middleware{around("endpoint")}}
	}
	mw := []Middleware{around("v1")}
	routes := []Route{
		route("get", "/u/new"), route("POST", "/u/new"),
		route("GET", "/u/{id}"), route("POST", "/u/{id}"),
		route("GET", "/{id}/x"), route("GET", "/first/{tail}"),
	}
	v1 := Group("/v1", mw, routes...)
	grouped := Group("/api", []Middleware{around("api")}, v1...)
	mw[0], routes[0].Middleware[0], v1[0].Middleware[0] = nil, nil, nil
	if routes[0].Pattern != "/u/new" || v1[0].Pattern != "/v1/u/new" {
		t.Fatal("Group rewrote a caller-owned route")
	}
	app := mustServer(t, Options{Events: event.New(), Routes: grouped, Global: []Middleware{around("all")}, MaxJSONBytes: 10})
	for _, tc := range []struct {
		method, path, body string
		code               int
	}{
		{"GET", "/api/v1/u/new", "/api/v1/u/new||", 200},
		{"GET", "/api/v1/u/a%2Fb", "/api/v1/u/{id}|a%2Fb|", 200},
		{"GET", "/api/v1/first/x", "/api/v1/{id}/x|first|", 200},
		{"GET", "/api/v1/first/other", "/api/v1/first/{tail}||other", 200},
		{"PUT", "/api/v1/u/new", "Allow: GET, POST, GET, POST", 405},
		{"GET", "/api/v1/u/", "Not Found", 404},
		{"HEAD", "/api/v1/u/new", "", 200},
	} {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		var want []string
		if tc.code == 200 {
			want = []string{"endpoint", "v1", "api", "all"}
		}
		if w.Code != tc.code || w.Body.String() != tc.body || !slices.Equal(w.Header().Values("Layer"), want) {
			t.Errorf("%s %s: %d %q %#v", tc.method, tc.path, w.Code, w.Body.String(), w.Header())
		}
	}
}

func TestStrictOptions(t *testing.T) {
	args := Options{Events: event.New(), MaxJSONBytes: 1}
	for _, pair := range [][2]string{
		{"/{word}", "/static"}, {"/a/{word}", "/a/{alias}"}, {"/a", "/a"},
		{"/ok", "/foo[/{bar}]"}, {"/ok", "/{1word}"}, {"/ok", "/{word:[0-9]+}"},
	} {
		args.Routes = []Route{{"GET", pair[0], defaultText, nil}, {"get", pair[1], defaultText, nil}}
		if _, err := NewServer(args); err == nil {
			t.Errorf("accepted %v", pair)
		}
	}
	args.Routes = nil
	args.MaxJSONBytes = 0
	if _, err := NewServer(args); err == nil {
		t.Error("unbounded JSON accepted")
	}
}

func TestInputPresenceAndBody(t *testing.T) {
	data := `{"nil":null,"s":"","f":false,"z":0,"a":[{"n":9007199254740993}],"b":{"c":2},"q":"body"}`
	handle := func(r *http.Request) (Response, error) {
		raw, err := io.ReadAll(r.Body)
		if err != nil || string(raw) != data {
			t.Fatal("raw body not restored")
		}
		in := Inputs(r)
		for _, tc := range []struct {
			key   string
			value any
			ok    bool
		}{
			{"nil", nil, true}, {"missing", nil, false}, {"s", "", true}, {"f", false, true},
			{"z", json.Number("0"), true}, {"a.0.n", json.Number("9007199254740993"), true},
			{"a.1.n", nil, false}, {"a.00.n", nil, false}, {"a.-1", nil, false}, {"nil.x", nil, false},
			{"q", "", true}, {"b.c", nil, false},
		} {
			if val, found := in.Get(tc.key); val != tc.value || found != tc.ok {
				t.Errorf("%q got %#v %v", tc.key, val, found)
			}
		}
		if val, found := in.Post("b.c"); !found || val != json.Number("2") {
			t.Error("lost body subtree")
		}
		return Text(200, "ok"), nil
	}
	app := mustServer(t, Options{Events: event.New(), MaxJSONBytes: int64(len(data)), Routes: []Route{{"POST", "/", handle, nil}}})
	r := httptest.NewRequest("POST", "/?q=1&q=&b=override", strings.NewReader(data))
	r.Header.Set("Content-Type", "Text/JSON; charset=utf-8")
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
}

func TestParserPrecedesRouting(t *testing.T) {
	d := event.New()
	for _, name := range []string{Received, Handled, Terminated} {
		if err := d.On(name, 0, func(context.Context, any) error {
			t.Fatalf("unexpected %s", name)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	app := mustServer(t, Options{Events: d, MaxJSONBytes: 6})
	for _, tc := range []struct {
		data string
		code int
	}{
		{"{", 400}, {"{}{}", 400}, {"\xff", 400}, {"1234567", 413},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/absent", strings.NewReader(tc.data))
		r.Header.Set("Content-Type", "application/json")
		app.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Error(tc.data, w.Code)
		}
	}
}

func TestCallbackRecovery(t *testing.T) {
	for _, mode := range []string{"exception", "handled-error", "handled-panic", "terminated-panic"} {
		t.Run(mode, func(t *testing.T) {
			d := event.New()
			ended := 0
			if err := d.On(Handled, 0, func(_ context.Context, p any) error {
				snapshot := p.(*RequestEvent).Response
				snapshot.Status = 999
				snapshot.Headers.Set("X-Leak", "1")
				if len(snapshot.Body) > 0 {
					snapshot.Body[0] = 'X'
				}
				if mode == "handled-panic" {
					panic("private")
				}
				if mode == "handled-error" {
					return errors.New("failed")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			want := 200
			text := "ok"
			if mode == "exception" {
				want = 400
				text = ""
			}
			if err := d.On(Terminated, 0, func(_ context.Context, p any) error {
				ended++
				e := p.(*RequestEvent)
				if e.Response.Status != want || (e.Err != nil) != (mode == "exception") {
					t.Error("observer changed original result")
				}
				if mode == "terminated-panic" {
					panic("private")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			h := func(*http.Request) (Response, error) {
				if mode == "exception" {
					return Response{}, errors.New("first")
				}
				return Text(200, "ok"), nil
			}
			app := mustServer(t, Options{Events: d, MaxJSONBytes: 100, Routes: []Route{{"GET", "/", h, nil}},
				Exceptions: []ExceptionHandler{func(*http.Request, error) (Response, bool) { panic("private") }},
			})
			w := httptest.NewRecorder()
			app.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
			if w.Code != want || w.Body.String() != text || w.Header().Get("X-Leak") != "" || ended != 1 {
				t.Fatalf("%d %s %v %d", w.Code, w.Body, w.Header(), ended)
			}
		})
	}
}

func TestCancellationAtEntryAndAfterReceived(t *testing.T) {
	for _, early := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		if early {
			cancel()
		}
		d := event.New()
		var events []string
		for _, phase := range []string{Received, Handled, Terminated} {
			if err := d.On(phase, 0, func(c context.Context, p any) error {
				events = append(events, phase)
				if phase == Received {
					cancel()
				} else if c.Err() != context.Canceled || p.(*RequestEvent).Err != context.Canceled {
					t.Errorf("missing cancellation at %s", phase)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		app := mustServer(t, Options{Events: d, MaxJSONBytes: 100, Routes: []Route{{"GET", "/", defaultText, nil}}})
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", "/", nil))
		cancel()
		if w.Code != 408 || early && len(events) != 0 || !early && !slices.Equal(events, []string{Received, Handled, Terminated}) {
			t.Errorf("early=%t got %d %v", early, w.Code, events)
		}
	}
}

// This uses net/http's actual TCP cancellation, not a manually closed Done channel.
func TestClientDisconnect(t *testing.T) {
	started := make(chan struct{})
	ended := make(chan error, 1)
	d := event.New()
	if err := d.On(Terminated, 0, func(ctx context.Context, p any) error {
		e := p.(*RequestEvent)
		if ctx.Err() != context.Canceled || e.Err != context.Canceled || e.Response.Status != 408 {
			ended <- errors.New("no canceled outcome")
		} else {
			ended <- nil
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wait := func(r *http.Request) (Response, error) {
		close(started)
		select {
		case <-r.Context().Done():
			return Response{}, r.Context().Err()
		case <-time.After(5 * time.Second):
			return Response{}, errors.New("server did not see client cancellation")
		}
	}
	app := mustServer(t, Options{Events: d, MaxJSONBytes: 100, Routes: []Route{{"GET", "/", wait, nil}}})
	s := httptest.NewServer(app)
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, "GET", s.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := make(chan error, 1)
	go func() {
		res, err := s.Client().Do(r)
		if res != nil {
			_ = res.Body.Close()
		}
		client <- err
	}()
	select {
	case <-started:
		cancel()
	case err := <-client:
		t.Fatalf("client exited early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := <-client; !errors.Is(err, context.Canceled) {
		t.Fatalf("client: %v", err)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("missing terminated event")
	}
}
