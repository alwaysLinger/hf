package admission

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/governance"
	"github.com/hyperf/hf/rpc"
	"github.com/hyperf/hf/telemetry"
	"github.com/hyperf/hf/web"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRouteAndRPC(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, err := NewClient("http://stock.invalid/rpc")
		if err != nil {
			t.Fatal(err)
		}

		// Keep the real RPC encoder, response validation, policy and metrics.
		// Only the HTTP transport is simulated.
		attempts, logical := 0, 0
		client.Recorder = telemetry.NewRecorder(func(_ context.Context, s telemetry.CompletedSpan) {
			if s.Role == "client" {
				logical++
			}
		})
		client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			defer r.Body.Close()
			attempts++
			var call struct {
				Method string
				Params item
			}
			want := "/stock/lookup"
			if attempts == 3 {
				want = "/stock/reserve"
			}
			if err := json.NewDecoder(r.Body).Decode(&call); err != nil || call.Method != want || call.Params.SKU != "42" {
				t.Fatalf("attempt %d: %+v %v", attempts, call, err)
			}
			res := httptest.NewRecorder()
			if attempts == 2 {
				fmt.Fprintf(res, `{"jsonrpc":"2.0","id":%q,"result":{"available":7}}`, r.Header.Get("X-Request-ID"))
			} else {
				res.WriteHeader(503)
			}
			return res.Result(), nil
		})
		auth := func(_ context.Context, token string) (web.Principal, error) {
			// Test identities only.
			return web.Principal{Subject: strings.TrimPrefix(token, "token-")}, nil
		}
		routes, err := Routes(auth, client)
		if err != nil {
			t.Fatal(err)
		}
		app, err := web.New(event.New(), routes, nil, web.JSONExceptions(nil))
		if err != nil {
			t.Fatal(err)
		}
		check := func(user, method string, status int, retry string, calls, tries int) {
			t.Helper()
			req := httptest.NewRequest(method, "/stock/42", nil)
			if user != "" {
				req.Header.Set("Authorization", "Bearer token-"+user)
			}
			res := httptest.NewRecorder()
			app.ServeHTTP(res, req)
			if res.Code != status || res.Header().Get("Retry-After") != retry || logical != calls || attempts != tries {
				t.Fatalf("%s %s: HTTP %d, retry=%q, calls=%d, attempts=%d", user, method, res.Code, res.Header().Get("Retry-After"), logical, attempts)
			}
		}
		check("", "GET", 401, "", 0, 0)
		check("alice", "GET", 200, "", 1, 2)    // 503 then success
		check("alice", "POST", 429, "60", 1, 2) // shared subject budget
		check("bob", "POST", 503, "", 2, 3)     // reservation must not be replayed
		check("carol", "GET", 503, "60", 2, 3)  // no free subject slot
		time.Sleep(time.Minute)
		check("carol", "GET", 503, "", 3, 5) // second failed logical call
		check("dave", "GET", 503, "", 4, 5)  // open circuit, no network attempt
	})
}

func TestBreakerAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, err := NewClient("http://stock.invalid/rpc")
		if err != nil {
			t.Fatal(err)
		}

		// Exercise the same policy in isolation. Do not wrap an RPC in another
		// retry loop. A failed *logical* call counts once, even after a retry.
		policy := client.Policy
		transient := func(err error) bool { return errors.Is(err, rpc.HTTPError(503)) }
		attempts := 0
		down := func(context.Context, int) error { attempts++; return rpc.HTTPError(503) }
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		time.AfterFunc(10*time.Millisecond, cancel)
		err = policy.DoWithBackoff(ctx, true, transient, nil, down)
		if !errors.Is(err, context.Canceled) || attempts != 1 {
			t.Fatal(err, attempts)
		}

		check := func(want error, tries int) {
			t.Helper()
			err := policy.DoWithBackoff(t.Context(), true, transient, nil, down)
			if !errors.Is(err, want) || attempts != tries {
				t.Fatal(err, attempts)
			}
		}
		check(rpc.HTTPError(503), 3)
		check(rpc.HTTPError(503), 5)
		check(governance.ErrOpen, 5)
		time.Sleep(5 * time.Second)
		release := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- policy.DoWithBackoff(t.Context(), true, transient, nil, func(context.Context, int) error {
				<-release
				return nil
			})
		}()
		synctest.Wait() // one half-open probe is in flight
		err = policy.DoWithBackoff(t.Context(), true, transient, nil, down)
		close(release)
		if !errors.Is(err, governance.ErrOpen) || attempts != 5 {
			t.Fatal(err, attempts)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if err := policy.DoWithBackoff(t.Context(), true, transient, nil, func(context.Context, int) error { return nil }); err != nil {
			t.Fatal(err)
		}
	})
}
