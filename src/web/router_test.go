package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/huangdijia/hyperf-go/src/event"
	"github.com/huangdijia/hyperf-go/src/validation"
)

func namedResponse(r *http.Request) (Response, error) {
	res := Text(200, "ok")
	res.Headers.Set("ID", r.PathValue("id"))
	return res, nil
}

func mounted(t *testing.T, rt *Router, handlers ...ExceptionHandler) *App {
	t.Helper()
	bus, _ := event.NewNamed(nil)
	opts, err := rt.Mount(Options{Events: bus, MaxJSONBytes: 4096, Exceptions: handlers})
	if err != nil {
		t.Fatal(err)
	}
	return mustServer(t, opts)
}

func TestNamedRouter(t *testing.T) {
	var steps []string
	around := func(label string) Middleware {
		return func(next Handler) Handler {
			return func(r *http.Request) (Response, error) {
				steps = append(steps, label)
				defer func() { steps = append(steps, "/"+label) }()
				return next(r)
			}
		}
	}
	groups := []Middleware{around("group")}
	route := NamedRoute{"files.show", Route{"get", "/files/{id}", namedResponse, []Middleware{around("endpoint")}}}
	group := NamedGroup("/api", groups, route)
	globals := []Middleware{around("global")}
	router, err := NewRouter(globals, group...)
	if err != nil {
		t.Fatal(err)
	}
	groups[0], group[0].Route.Middleware[1], globals[0] = nil, nil, nil
	snapshot, _ := router.Mount(Options{})
	snapshot.Routes[0].Middleware[0] = nil
	target, err := router.URL("files.show", map[string]string{"id": "深 圳?#%"}, url.Values{"z": {"1", "2"}, "a": {"hi &"}})
	if err != nil || target != "/api/files/%E6%B7%B1%20%E5%9C%B3%3F%23%25?a=hi+%26&z=1&z=2" {
		t.Fatal(target, err)
	}
	app := mounted(t, router)
	rr := httptest.NewRecorder()
	app.ServeHTTP(rr, httptest.NewRequest("GET", target, nil))
	got, e := url.PathUnescape(rr.Header().Get("ID"))
	if e != nil || rr.Code != 200 || got != "深 圳?#%" || strings.Join(steps, ",") != "global,group,endpoint,/endpoint,/group,/global" {
		t.Fatal(got, steps)
	}
	for method, status := range map[string]int{"DELETE": 405, "HEAD": 200} {
		steps = nil
		rr = httptest.NewRecorder()
		app.ServeHTTP(rr, httptest.NewRequest(method, target, nil))
		if rr.Code != status || (status == 405 && (rr.Header().Get("Allow") != "GET" || strings.Join(steps, ",") != "global,/global")) || (method == "HEAD" && rr.Body.Len() != 0) {
			t.Fatal(method, steps, rr)
		}
	}
}

func TestNamedRouterRejections(t *testing.T) {
	base := NamedRoute{"one", Route{"GET", "/a/{id}", namedResponse, nil}}
	rt, err := NewRouter(nil, base)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/a/{n}", "/{x}/z", "/a/b", "/a/{x}/{x}", "//evil.test", "/x/../y", "/x/%2f", "/a/{a:b}", "/a?x", "/x/./y", "/x//y", "bad"} {
		if _, err := NewRouter(nil, base, NamedRoute{"two", Route{"get", path, namedResponse, nil}}); err == nil {
			t.Error(path)
		}
	}
	for _, item := range []NamedRoute{{"one", Route{"POST", "/ok", namedResponse, nil}}, {"", base.Route}, {"bad", Route{"GET", "/ok", nil, nil}}, {"bad", Route{"a\nb", "/ok", namedResponse, nil}}, {"bad", Route{"GET", "/ok", namedResponse, []Middleware{nil}}}} {
		if _, err := NewRouter(nil, base, item); err == nil {
			t.Error(item)
		}
	}
	if _, err := NewRouter([]Middleware{nil}); err == nil {
		t.Fatal("nil middleware")
	}
	for _, v := range []string{"", ".", "..", "a/b", "a\\b", "x\n", "\xff"} {
		if _, err = rt.URL("one", map[string]string{"id": v}, nil); err == nil {
			t.Error(v)
		}
	}
	if _, err = rt.URL("one", map[string]string{"id": "ok", "extra": "!"}, nil); err == nil {
		t.Error("extra")
	}
	if _, err = rt.URL("missing", nil, nil); err == nil {
		t.Error("unknown")
	}
}

func TestErrorHeaders(t *testing.T) {
	challengeResponse, _ := JSONExceptions(nil)(httptest.NewRequest("GET", "/", nil),
		WithErrorHeaders(&HTTPError{401, "unauthorized"}, http.Header{"WWW-Authenticate": {"Bearer"}}))
	if challengeResponse.Headers.Get("WWW-Authenticate") != "Bearer" {
		t.Fatal(challengeResponse.Headers)
	}
	headers := http.Header{"Retry-After": {"15"}, "Set-Cookie": {"sensitive"}}
	cause := &HTTPError{429, "too many"}
	err := WithErrorHeaders(cause, headers)
	headers.Set("Retry-After", "42")
	if !errors.Is(err, cause) || WithErrorHeaders(nil, headers) != nil {
		t.Fatal("lost cause")
	}
	router, _ := NewRouter(nil, NamedRoute{"fail", Route{"GET", "/", func(*http.Request) (Response, error) {
		return Response{}, fmt.Errorf("internal: %w", err)
	}, nil}})
	shared := Text(429, "custom")
	for i, handler := range []ExceptionHandler{nil, JSONExceptions(nil), func(*http.Request, error) (Response, bool) { return shared, true }} {
		var handlers []ExceptionHandler
		if handler != nil {
			handlers = append(handlers, handler)
		}
		app := mounted(t, router, handlers...)
		rr := httptest.NewRecorder()
		app.ServeHTTP(rr, httptest.NewRequest("GET", "/", nil))
		if rr.Code != 429 || rr.Header().Get("Retry-After") != "15" || rr.Header().Get("Set-Cookie") != "" || shared.Headers.Get("Retry-After") != "" {
			t.Fatal(i, rr)
		}
	}
	for _, v := range []string{"bad\r\nX-Test: 55", "\x00"} {
		invalid, _ := JSONExceptions(nil)(httptest.NewRequest("GET", "/", nil), &HTTPError{405, "Allow: GET" + v})
		if invalid.Headers.Get("Allow") != "" {
			t.Fatal("invalid Allow", invalid.Headers)
		}
		res := Text(429, "")
		applyErrorHeaders(&res, WithErrorHeaders(cause, http.Header{"Retry-After": {v}}))
		if res.Headers.Get("Retry-After") != "" {
			t.Error("unsafe header")
		}
	}
}

func TestHyperfRouter(t *testing.T) {
	if os.Getenv("M11_PHP") != "1" {
		t.Skip("requires isolated PHP and Hyperf")
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("missing absolute PHP runtime")
	}
	cases := [][2]string{{"GET", "/api/v1/files/0"}, {"HEAD", "/api/v1/files/9"}, {"POST", "/api/v1/files/x%20y"}, {"DELETE", "/api/v1/files/1"}, {"GET", "/api/v1/files/"}, {"GET", "/api/v1/unknown"}}
	cmd := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "-d", "swoole.use_shortname=Off", "testdata/router.php")
	data, _ := json.Marshal(cases)
	cmd.Stdin = bytes.NewReader(data)
	raw, err := cmd.CombinedOutput()
	var expected [][]any
	if err != nil || json.Unmarshal(raw, &expected) != nil || len(expected) != len(cases) {
		t.Fatalf("%v: %s", err, raw)
	}
	layer := func(name string) Middleware {
		return func(next Handler) Handler {
			return func(r *http.Request) (Response, error) {
				res, err := next(r)
				res.Headers["Layers"] = slices.Concat([]string{name}, res.Headers["Layers"])
				return res, err
			}
		}
	}
	var routes []NamedRoute
	for _, method := range []string{"get", "post"} {
		routes = append(routes, NamedRoute{method, Route{method, "/files/{id}", namedResponse, []Middleware{layer("endpoint")}}})
	}
	rt, err := NewRouter(nil, NamedGroup("/api", []Middleware{layer("outer")}, NamedGroup("/v1", []Middleware{layer("version")}, routes...)...)...)
	if err != nil {
		t.Fatal(err)
	}
	app := mounted(t, rt, JSONExceptions(nil))
	for i, c := range cases {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(c[0], c[1], nil))
		values := []any{float64(w.Code), w.Header().Get("ID"), strings.Join(w.Header().Values("Layers"), ","), w.Header().Get("Allow")}
		if !slices.Equal(expected[i], values) {
			t.Fatalf("%v PHP %v Go %v", c, expected[i], values)
		}
		t.Log(c[0], c[1], values)
	}
}

func TestErrorHeadersTextFallback(t *testing.T) {
	for status, cause := range map[int]error{403: validation.ErrUnauthorized, 422: &validation.Errors{}, 500: validation.ErrRules} {
		rt, err := NewRouter(nil, NamedRoute{Name: "input", Route: Route{Method: "GET", Pattern: "/", Handle: func(*http.Request) (Response, error) {
			return Response{}, fmt.Errorf("private: %w", cause)
		}}})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		mounted(t, rt).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != status || w.Body.String() != http.StatusText(status) {
			t.Fatal(status, w.Code, w.Body.String())
		}
	}
}
