package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/huangdijia/hyperf-go/src/event"
)

func TestAccessBearerAndScopes(t *testing.T) {
	const private = "private-verifier-information"
	calls := 0
	resolve := func(ctx context.Context, token string) (Principal, error) {
		calls++
		switch token {
		case "abc._~+/-==":
			return Principal{Subject: "alice", Scopes: []string{"read", "write"}}, nil
		case "reader":
			return Principal{Subject: "bob", Scopes: []string{"read", "WRITE"}}, nil
		case "outage":
			return Principal{}, errors.New(private)
		case "blank":
			return Principal{Subject: " "}, nil
		case "oversize":
			return Principal{Subject: strings.Repeat("x", 257)}, nil
		default:
			return Principal{}, fmt.Errorf("%s: %w", private, ErrInvalidToken)
		}
	}
	required := []string{"read", "write"}
	guard := RequireScopes(required...)
	required[1] = "read"
	accepted := 0
	handler := func(r *http.Request) (Response, error) {
		accepted++
		p, ok := PrincipalFrom(r.Context())
		if !ok || p.Subject != "alice" || r.PathValue("id") != "7" {
			t.Fatal("lost principal or route")
		}
		return Text(200, p.Subject), nil
	}
	app := mustServer(t, Options{
		Events: event.New(), MaxJSONBytes: 100,
		Routes: Group("/v1", []Middleware{Bearer(resolve)},
			Route{Method: "GET", Pattern: "/orders/{id}", Middleware: []Middleware{guard}, Handle: handler}),
		Exceptions: ExceptionChain{
			func(_ *http.Request, err error) (Response, bool) {
				if strings.Contains(err.Error(), private) {
					t.Error("verifier error disclosed")
				}
				return Response{}, false
			}, JSONExceptions(nil),
		},
	})
	const rejected = `Bearer error="invalid_token"`
	const repeated = `Bearer error="invalid_request"`
	for _, tc := range []struct {
		headers   []string
		code      int
		challenge string
		resolved  int
	}{
		{nil, 401, "Bearer", 0},
		{[]string{"Basic ignored"}, 401, "Bearer", 0},
		{[]string{"Bearer"}, 401, rejected, 0},
		{[]string{"Bearer two words"}, 401, rejected, 0},
		{[]string{"Bearer =abc"}, 401, rejected, 0},
		{[]string{"Bearer old", "Bearer new"}, 400, repeated, 0},
		{[]string{"Bearer old, Bearer new"}, 400, repeated, 0},
		{[]string{"Bearer unknown"}, 401, rejected, 1},
		{[]string{"Bearer blank"}, 401, rejected, 1},
		{[]string{"Bearer oversize"}, 401, rejected, 1},
		{[]string{"Bearer outage"}, 503, "", 1},
		{[]string{"Bearer reader"}, 403, `Bearer error="insufficient_scope"`, 1},
		{[]string{"bEaReR   abc._~+/-=="}, 200, "", 1},
	} {
		req := httptest.NewRequest("GET", "/v1/orders/7?access_token=reader&scope=write", nil)
		for _, h := range tc.headers {
			req.Header.Add("Authorization", h)
		}
		rec := httptest.NewRecorder()
		before := calls
		app.ServeHTTP(rec, req)
		if rec.Code != tc.code || rec.Header().Get("WWW-Authenticate") != tc.challenge || calls-before != tc.resolved || strings.Contains(rec.Body.String(), private) {
			t.Fatalf("%v: got %d %v %q, calls %d", tc, rec.Code, rec.Header(), rec.Body.String(), calls-before)
		}
		if _, ok := PrincipalFrom(req.Context()); ok {
			t.Fatal("identity leaked into original context")
		}
	}
	if accepted != 1 {
		t.Fatal("unexpected handler admissions", accepted)
	}
}

func TestAccessPrincipalAndCancellation(t *testing.T) {
	scopes := []string{"read"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, "GET", "/", nil)
	req.Header.Set("Authorization", "Bearer valid")
	guard := Bearer(func(got context.Context, _ string) (Principal, error) {
		if got != ctx {
			t.Fatal("resolver did not get request context")
		}
		return Principal{Subject: "bob", Scopes: scopes}, nil
	})
	_, err := guard(func(r *http.Request) (Response, error) {
		scopes[0] = "write"
		p, ok := PrincipalFrom(r.Context())
		if !ok || p.Scopes[0] != "read" {
			t.Fatal("resolver retained access to scopes")
		}
		p.Scopes[0] = "admin"
		if p, _ := PrincipalFrom(r.Context()); p.Scopes[0] != "read" {
			t.Fatal("caller mutated principal")
		}
		return Text(200, "ok"), nil
	})(req)
	if err != nil {
		t.Fatal(err)
	}
	rejected := func(*http.Request) (Response, error) { t.Fatal("unexpected admission"); return Response{}, nil }
	var he *HTTPError
	if _, err = RequireScopes("read")(rejected)(req); !errors.As(err, &he) || he.Status != 401 {
		t.Fatal(err)
	}
	calls := 0
	guard = Bearer(func(context.Context, string) (Principal, error) {
		calls++
		cancel()
		return Principal{Subject: "bob"}, nil
	})
	for _, m := range []Middleware{guard, guard, RequireScopes("read")} {
		if _, err = m(rejected)(req); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestAccessInvalidConfiguration(t *testing.T) {
	endpoint := func(*http.Request) (Response, error) { return Text(200, "ok"), nil }
	for _, mw := range []Middleware{Bearer(nil), RequireScopes(), RequireScopes(""), RequireScopes("two words"), RequireScopes("read", "write\n")} {
		if _, err := NewServer(Options{Events: event.New(), MaxJSONBytes: 10,
			Routes: []Route{{Method: "GET", Pattern: "/", Handle: endpoint, Middleware: []Middleware{mw}}},
		}); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
}
