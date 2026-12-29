package hftest

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hyperf/hf/kernel"
	"github.com/hyperf/hf/web"
)

type countedBody struct {
	io.Reader
	closes int
}

func (b *countedBody) Close() error { b.closes++; return nil }

func TestClientHTTP(t *testing.T) {
	type key struct{}
	ctx := context.WithValue(t.Context(), key{}, "trace")
	auth := web.Bearer(func(ctx context.Context, token string) (web.Principal, error) {
		if token != "example" {
			return web.Principal{}, web.ErrInvalidToken
		}
		return web.Principal{Subject: "alice"}, nil
	})
	c := New(t, testBuild(func(a *kernel.App) error {
		a.Routes = []web.Route{
			{Method: "POST", Pattern: "/echo", Handle: func(r *http.Request) (web.Response, error) {
				if r.Context().Value(key{}) != "trace" || r.Header.Get("Content-Type") != "application/json" ||
					r.RequestURI != "/echo?q=a%20b" || r.URL.Query().Get("q") != "a b" {
					return web.Text(400, "incorrect request"), nil
				}
				data, err := io.ReadAll(r.Body)
				return web.Text(201, string(data)), err
			}},
			{Method: "POST", Pattern: "/private", Middleware: []web.Middleware{auth}, Handle: func(r *http.Request) (web.Response, error) {
				p, _ := web.PrincipalFrom(r.Context())
				return web.Text(200, p.Subject), nil
			}},
			{Method: "POST", Pattern: "/error", Handle: func(*http.Request) (web.Response, error) {
				return web.Response{}, errors.New("failed")
			}},
		}
		return nil
	}))
	for _, tc := range []struct {
		target string
		body   any
		code   int
		want   string
	}{
		{"/echo?q=a%20b", []int{1, 2}, 201, "[1,2]"},
		{"/echo?q=a%20b", nil, 201, "null"},
		{"/private", nil, 401, "Unauthorized"},
		{"/error", nil, 500, "Internal Server Error"},
	} {
		r, err := c.JSON(ctx, "POST", tc.target, tc.body)
		if err != nil || r.Code != tc.code || r.Body.String() != tc.want {
			t.Errorf("expected HTTP %d and the original response body", tc.code)
		}
	}
	for _, body := range []string{"{}", "{"} {
		b := &countedBody{Reader: strings.NewReader(body)}
		req := httptest.NewRequestWithContext(ctx, "POST", "/private", b)
		req.Header.Set("Authorization", "Bearer example")
		req.Header.Set("Content-Type", "application/json")
		r := c.Do(req)
		if b.closes != 1 || (body == "{}" && (r.Code != 200 || r.Body.String() != "alice")) || (body == "{" && r.Code != 400) {
			t.Error("expected original body cleanup and authenticated request or malformed JSON rejection")
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if r, err := c.JSON(canceled, "POST", "/private", nil); err != nil || r.Code != 408 {
		t.Fatal("expected HF to handle request cancellation")
	}
}

type badJSON struct{}

func (badJSON) MarshalJSON() ([]byte, error) { return nil, errors.New("sensitive") }

func TestClientInvalidJSONRequest(t *testing.T) {
	c := New(t, func() (*kernel.App, error) {
		return &kernel.App{HTTP: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("invalid request reached the server")
		})}, nil
	})
	ctx := t.Context()
	for _, tc := range []struct {
		ctx            context.Context
		method, target string
		body           any
	}{
		{nil, "POST", "/", nil},
		{ctx, "", "/", nil},
		{ctx, "bad sensitive", "/", nil},
		{ctx, "POST", "", nil},
		{ctx, "POST", "relative", nil},
		{ctx, "POST", "https://example.test/sensitive", nil},
		{ctx, "POST", "//example.test", nil},
		{ctx, "POST", "/#fragment", nil},
		{ctx, "POST", "/bad path", nil},
		{ctx, "POST", "/bad\r\nInjected: sensitive", nil},
		{ctx, "POST", "/sensitive%zz", nil},
		{ctx, "POST", "/?sensitive=%zz", nil},
		{ctx, "POST", "/", badJSON{}},
	} {
		r, err := c.JSON(tc.ctx, tc.method, tc.target, tc.body)
		if r != nil || err == nil || strings.Contains(err.Error(), "sensitive") {
			t.Error("expected a sanitized error and no response")
		}
	}
}
