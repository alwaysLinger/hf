package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/cache"
	"github.com/hyperf/hyperf-go/src/event"
	"github.com/redis/go-redis/v9"
)

func sharedApp(t *testing.T, admit func(context.Context, string) (time.Duration, error), count *atomic.Int32) http.Handler {
	t.Helper()
	limit, err := SharedRateLimit(admit)
	if err != nil {
		t.Fatal(err)
	}
	auth := Bearer(func(_ context.Context, token string) (Principal, error) {
		return Principal{Subject: token}, nil
	})
	handle := func(r *http.Request) (Response, error) {
		count.Add(1)
		return Text(200, "ok"), nil
	}
	return mustServer(t, Options{
		Events: event.New(), MaxJSONBytes: 100, Exceptions: ExceptionChain{JSONExceptions(nil)},
		Routes: Group("/api", []Middleware{auth, limit}, Route{Method: "GET", Pattern: "/a", Handle: handle}),
	})
}

func sharedRequest(app http.Handler, subject string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/api/a", nil)
	if subject != "" {
		req.Header.Set("Authorization", "Bearer "+subject)
	}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	return rec
}

func TestSharedAdmission(t *testing.T) {
	if _, err := SharedRateLimit(nil); err == nil {
		t.Fatal("nil admission function")
	}
	var count atomic.Int32
	app := sharedApp(t, func(_ context.Context, subject string) (time.Duration, error) {
		switch subject {
		case "alice":
			return 0, nil
		case "bob":
			return time.Second + 1, nil
		case "bad":
			return -1, nil
		}
		return 0, errors.New("private-backend")
	}, &count)
	for _, tc := range []struct {
		subject string
		status  int
		retry   string
	}{
		{"", 401, ""},
		{"alice", 200, ""},
		{"bob", 429, "2"},
		{"bad", 503, "1"},
		{"broken", 503, "1"},
	} {
		rec := sharedRequest(app, tc.subject)
		if rec.Code != tc.status || rec.Header().Get("Retry-After") != tc.retry || strings.Contains(rec.Body.String(), "private-backend") {
			t.Fatal(tc, rec.Code, rec.Header(), rec.Body)
		}
	}
	if count.Load() != 1 {
		t.Fatal(count.Load())
	}
}

func TestLiveSharedBudget(t *testing.T) {
	if os.Getenv("M28_LIVE") != "1" {
		t.Skip("requires disposable Redis")
	}
	namespace := "budget_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	var count atomic.Int32
	var apps []http.Handler
	var clients []*redis.Client
	for range 2 {
		client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:16379", MaxRetries: -1, ContextTimeoutEnabled: true})
		clients = append(clients, client)
		t.Cleanup(func() { client.Close() })
		store, err := cache.New(client, namespace)
		if err != nil {
			t.Fatal(err)
		}
		admit, err := store.RateLimit(8, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		apps = append(apps, sharedApp(t, admit, &count))
	}
	var wg sync.WaitGroup
	var rejected atomic.Int32
	for i := range 64 {
		wg.Go(func() {
			r := sharedRequest(apps[i%2], "alice")
			switch r.Code {
			case 200:
			case 429:
				rejected.Add(1)
				if seconds, err := strconv.Atoi(r.Header().Get("Retry-After")); err != nil || seconds < 1 || seconds > 8 {
					t.Error(r.Header())
				}
			default:
				t.Error(r.Code, r.Body)
			}
		})
	}
	wg.Wait()
	if count.Load() != 8 || rejected.Load() != 56 {
		t.Fatal(count.Load(), rejected.Load())
	}
	if sharedRequest(apps[0], "bob").Code != 200 {
		t.Fatal("budgets shared between subjects")
	}
	store, _ := cache.New(clients[1], namespace)
	conflict, _ := store.RateLimit(9, time.Minute)
	if _, err := conflict(t.Context(), "alice"); err == nil {
		t.Fatal("conflicting policy reset an active bucket")
	}
	refill, _ := store.RateLimit(2, 2*time.Second)
	for i := range 3 {
		wait, err := refill(t.Context(), "short")
		if err != nil || (wait > 0) != (i == 2) {
			t.Fatal(i, wait, err)
		}
		if wait > 0 {
			time.Sleep(wait + 30*time.Millisecond)
		}
	}
	if wait, err := refill(t.Context(), "short"); err != nil || wait != 0 {
		t.Fatal(wait, err)
	}
	clients[0].Close()
	if sharedRequest(apps[0], "carol").Code != 503 || count.Load() != 9 {
		t.Fatal("backend failure admitted traffic")
	}
}
