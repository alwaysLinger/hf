package sentry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/hyperf/hyperf-go/src/event"
	"github.com/hyperf/hyperf-go/src/web"
)

type diagnosticError struct{}

func (*diagnosticError) Error() string { return "canary: SELECT token FROM credentials" }

func diagnosticHandler(r *http.Request) (web.Response, error) {
	err := &diagnosticError{}
	switch r.PathValue("case") {
	case "panic":
		panic(err)
	case "direct":
		return web.Response{}, WithStack(err)
	case "wrapped":
		return web.Response{}, fmt.Errorf("canary wrapper: %w", WithStack(err))
	default:
		return web.Response{}, err
	}
}

func TestSentryDiagnostics(t *testing.T) {
	cause := &diagnosticError{}
	wrapped := WithStack(cause)
	var target *diagnosticError
	if WithStack(nil) != nil || !errors.Is(wrapped, cause) || !errors.As(wrapped, &target) || target != cause {
		t.Fatal("stack wrapper changed error identity")
	}

	for _, tc := range []struct{ name, summary, want string }{
		{"default", "", "error"},
		{"wrapped", "order declined", "order declined"},
		{"direct", "order declined", "order declined"},
		{"boundary", strings.Repeat("x", 256), strings.Repeat("x", 256)},
		{"invalid-utf8", "\xff", "error"},
		{"ordinary", "safe summary", "safe summary"},
		{"panic", "unused", "panic"},
		{"callback-panic", "", "error"},
		{"oversize", strings.Repeat("界", 86), "error"},
		{"blank", "   ", "error"},
		{"multiline", "one\ntwo", "error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			received := make(chan []byte, 2)
			server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				received <- body
			}))
			defer server.Close()
			i, release, err := NewIntegration(settings(server.URL))
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			calls := 0
			if tc.name != "default" {
				i.Client.SetDiagnostics(Diagnostics{
					InAppPrefixes: []string{"github.com/hyperf/hyperf-go/src/sentry"},
					Summary: func(err error) string {
						calls++
						var named *diagnosticError
						if !errors.As(err, &named) {
							t.Error("lost original error")
						}
						if tc.name == "callback-panic" {
							panic("canary callback")
						}
						return tc.summary
					},
				})
			}
			app, err := web.NewServer(web.Options{
				Events: event.New(), MaxJSONBytes: 256, Global: []web.Middleware{i.Middleware(false)},
				Routes: []web.Route{{Method: "GET", Pattern: "/fail/{case}", Handle: diagnosticHandler}},
			})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest("GET", "/fail/"+tc.name+"?q=canary", nil)
			req.Header.Set("Traceparent", parent) // Unsampled traces still report exceptions.
			req.Header.Set("Authorization", "Bearer canary")
			w := httptest.NewRecorder()
			app.ServeHTTP(w, req)
			if err := release(); err != nil {
				t.Fatal(err)
			}
			wantCalls := 1
			if tc.name == "default" || tc.name == "panic" {
				wantCalls = 0
			}
			if w.Code != 500 || len(received) != 1 || calls != wantCalls {
				t.Fatalf("status=%d envelopes=%d summary calls=%d", w.Code, len(received), calls)
			}

			raw := <-received
			lines := bytes.Split(raw, []byte{'\n'})
			var item map[string]any
			var data struct {
				Tags        map[string]string
				Fingerprint []string
				Exception   struct {
					Values []struct {
						Type, Value string
						Stacktrace  struct {
							Frames []struct {
								Function, Filename string
								Lineno             int
								InApp              bool `json:"in_app"`
							}
						}
					}
				}
			}
			if bytes.Contains(raw, []byte("canary")) || len(lines) != 4 ||
				json.Unmarshal(lines[1], &item) != nil || item["type"] != "event" ||
				json.Unmarshal(lines[2], &data) != nil || len(data.Exception.Values) != 1 {
				t.Fatal("invalid or unredacted exception envelope")
			}
			ex := data.Exception.Values[0]
			kind := "error"
			if tc.name == "panic" {
				kind = "panic"
			}
			if ex.Value != tc.want || data.Tags["kind"] != kind || data.Tags["role"] != "http" ||
				!slices.Equal(data.Fingerprint, []string{"{{ default }}", "http", kind, ex.Type}) {
				t.Fatal("unexpected value or grouping", ex.Value, data.Tags, data.Fingerprint)
			}
			if tc.name != "wrapped" && ex.Type != "diagnosticError" {
				t.Fatalf("changed error type: %s", ex.Type)
			}
			business := tc.name == "direct" || tc.name == "wrapped" || tc.name == "panic"
			for _, frame := range ex.Stacktrace.Frames {
				if business && strings.HasSuffix(frame.Function, ".diagnosticHandler") &&
					frame.Filename == "diagnostics_test.go" && frame.Lineno > 0 && frame.InApp {
					return
				}
				if !business && strings.HasSuffix(frame.Function, "telemetry.(*Signals).Guard") && !frame.InApp {
					return
				}
			}
			t.Fatal("missing expected source or capture frame", ex.Stacktrace.Frames)
		})
	}
}
