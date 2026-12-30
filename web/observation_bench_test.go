package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/hyperf/hf/event"
)

type discardResponse struct{ headers http.Header }

func (w discardResponse) Header() http.Header       { return w.headers }
func (discardResponse) WriteHeader(int)             {}
func (discardResponse) Write(p []byte) (int, error) { return len(p), nil }

func BenchmarkResponseEvents(b *testing.B) {
	for _, listeners := range []int{0, 1, 4} {
		for _, size := range []int{0, 64 << 10, 1 << 20} {
			b.Run(fmt.Sprintf("listeners=%d/bytes=%d", listeners, size), func(b *testing.B) {
				bus, err := event.NewNamed(nil)
				if err != nil {
					b.Fatal(err)
				}
				observed := 0
				observe := func(_ context.Context, _ any) error { observed++; return nil }
				for range listeners {
					for _, name := range []string{Handled, Terminated} {
						if err := bus.On(name, 0, observe); err != nil {
							b.Fatal(err)
						}
					}
				}
				response := Response{Status: 200, Headers: http.Header{"X-Item": {"tea"}}, Body: make([]byte, size)}
				app, err := NewServer(Options{MaxJSONBytes: 1024, Events: bus, Routes: []Route{{Method: "GET", Pattern: "/items", Handle: func(*http.Request) (Response, error) { return response, nil }}}})
				if err != nil {
					b.Fatal(err)
				}
				w := discardResponse{http.Header{}}
				req := httptest.NewRequest("GET", "/items", nil)
				app.ServeHTTP(w, req)
				observed = 0
				b.ReportAllocs()
				for b.Loop() {
					app.ServeHTTP(w, req)
				}
				if observed != 2*listeners*b.N {
					b.Fatal("missing response events", observed)
				}
			})
		}
	}
}

func BenchmarkRouteLookup(b *testing.B) {
	for _, count := range []int{1, 128, 1024} {
		routes := make([]Route, count)
		for j := range routes {
			routes[j] = Route{Method: "GET", Pattern: "/api/items/" + strconv.Itoa(j), Handle: func(*http.Request) (Response, error) { return Response{Status: 200}, nil }}
		}
		app, err := NewServer(Options{Events: event.New(), MaxJSONBytes: 1024, Routes: routes})
		if err != nil {
			b.Fatal(err)
		}
		for _, tc := range []struct {
			name  string
			index int
		}{{"first", 0}, {"last", count - 1}, {"miss", count}} {
			b.Run(fmt.Sprintf("routes=%d/%s", count, tc.name), func(b *testing.B) {
				req := httptest.NewRequest("GET", "/api/items/"+strconv.Itoa(tc.index), nil)
				_, err := app.resolve(req)(req)
				if (err != nil) != (tc.index == count) {
					b.Fatal(tc.name, err)
				}
				b.ReportAllocs()
				for b.Loop() {
					_ = app.resolve(req)
				}
			})
		}
	}
}
