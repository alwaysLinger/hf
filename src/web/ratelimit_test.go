package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/huangdijia/hyperf-go/src/event"
)

func TestRateLimitRefillCapacityAndSharing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limit, err := RateLimit(2, 3*time.Second, 2)
		if err != nil {
			t.Fatal(err)
		}
		auth := Bearer(func(_ context.Context, token string) (Principal, error) {
			return Principal{Subject: token}, nil
		})
		handle := func(r *http.Request) (Response, error) { return Text(200, "ok"), nil }
		app := mustServer(t, Options{
			Events: event.New(), MaxJSONBytes: 100, Exceptions: ExceptionChain{JSONExceptions(nil)},
			Routes: Group("/api", []Middleware{auth, limit}, Route{Method: "GET", Pattern: "/a", Handle: handle}, Route{Method: "GET", Pattern: "/b", Handle: handle}),
		})
		check := func(subject, path string, code int, retry string) {
			t.Helper()
			req := httptest.NewRequest("GET", "/api/"+path, nil)
			req.Header.Set("Authorization", "Bearer "+subject)
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, req)
			if rec.Code != code || rec.Header().Get("Retry-After") != retry {
				t.Fatalf("subject %s path %s: %d %v", subject, path, rec.Code, rec.Header())
			}
		}
		check("alice", "a", 200, "")
		check("alice", "b", 200, "")
		check("alice", "a", 429, "2")
		check("bob", "a", 200, "")
		check("carol", "b", 503, "3")
		check("alice", "a", 429, "2")
		time.Sleep(1500 * time.Millisecond)
		check("alice", "a", 200, "")
		check("alice", "b", 429, "2")
		check("carol", "b", 503, "2")
		time.Sleep(1500 * time.Millisecond)
		check("carol", "b", 200, "") // Bob's quota is fully replenished.
		check("alice", "a", 200, "")
		check("alice", "b", 429, "2")
		check("bob", "a", 503, "3")
	})
}

func TestRateLimitConcurrentAdmission(t *testing.T) {
	limit, err := RateLimit(9, time.Hour, 1)
	if err != nil {
		t.Fatal(err)
	}
	var accepted, limited atomic.Int32
	handler := Bearer(func(context.Context, string) (Principal, error) {
		return Principal{Subject: "same-user"}, nil
	})(limit(func(*http.Request) (Response, error) {
		accepted.Add(1)
		return Text(200, "ok"), nil
	}))
	var wg sync.WaitGroup
	for i := range 80 {
		wg.Go(func() {
			req := httptest.NewRequest("GET", "/", nil)
			if i%2 == 0 {
				req.Header.Set("Authorization", "Bearer token1")
			} else {
				req.Header.Set("Authorization", "Bearer token2")
			}
			if _, err := handler(req); err != nil {
				var he *HTTPError
				if !errors.As(err, &he) || he.Status != 429 {
					t.Error(err)
					return
				}
				limited.Add(1)
			}
		})
	}
	wg.Wait()
	if accepted.Load() != 9 || limited.Load() != 71 {
		t.Fatal(accepted.Load(), limited.Load())
	}
}

func TestRateLimitMissingIdentityCancellationAndConfig(t *testing.T) {
	if strconv.IntSize == 64 {
		if _, err := RateLimit(int(^uint(0)>>1), time.Second, 1); err == nil {
			t.Fatal("accepted an unrepresentable bucket limit")
		}
	}
	for _, tc := range []struct {
		n           int
		d           time.Duration
		maxSubjects int
	}{{0, time.Second, 1}, {1, -1, 1}, {1, time.Second, 0}} {
		if _, err := RateLimit(tc.n, tc.d, tc.maxSubjects); err == nil {
			t.Fatal(tc)
		}
	}
	limit, err := RateLimit(1, time.Hour, 1)
	if err != nil {
		t.Fatal(err)
	}
	fn := limit(func(*http.Request) (Response, error) { return Text(200, "ok"), nil })
	req := httptest.NewRequest("GET", "/", nil)
	var he *HTTPError
	if _, err := fn(req); !errors.As(err, &he) || he.Status != 401 {
		t.Fatal(err)
	}
	ctx := context.WithValue(req.Context(), principalKey{}, Principal{Subject: "someone"})
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := fn(req.WithContext(stopped)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if res, err := fn(req.WithContext(ctx)); err != nil || res.Status != 200 {
		t.Fatal(res, err)
	}
}
