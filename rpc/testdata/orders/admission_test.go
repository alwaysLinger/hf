package orders

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/cache"
	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/web"
	"github.com/redis/go-redis/v9"
)

func checkAdmission(t *testing.T, invoke func(ctx context.Context, caller int, id string) error) {
	t.Helper()
	addr, err := netip.ParseAddrPort(os.Getenv("HF_ORDERS_REDIS"))
	if err != nil || addr.Addr().String() != "127.0.0.1" || addr.Port() == 0 {
		t.Fatal("expected isolated Redis at 127.0.0.1:PORT")
	}
	namespace := "orders_" + rand.Text()
	type admission func(context.Context, string) (time.Duration, error)
	var gates [2]atomic.Value
	var clients [2]*redis.Client
	connect := func(i int) {
		c := redis.NewClient(&redis.Options{Addr: addr.String(), MaxRetries: -1, ContextTimeoutEnabled: true})
		clients[i] = c
		store, err := cache.New(c, namespace)
		check(t, err)
		// The first whole token takes 450 seconds to refill.
		admit, err := store.RateLimit(8, time.Hour)
		check(t, err)
		gates[i].Store(admission(admit))
	}
	defer func() {
		for _, c := range clients {
			if c != nil {
				c.Close()
			}
		}
	}()
	connect(0)
	connect(1)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		key := func(subject string) string {
			return fmt.Sprintf("hf:cache:{%s}:rate:%x", namespace, sha256.Sum256([]byte(subject)))
		}
		if n, err := clients[1].Del(ctx, key("buyer"), key("other")).Result(); err != nil || n != 2 {
			t.Errorf("expected two test buckets to be removed, got %d: %v", n, err)
		}
	}()

	auth := web.Bearer(func(_ context.Context, token string) (web.Principal, error) {
		switch token {
		case "buyer-a", "buyer-b":
			return web.Principal{Subject: "buyer"}, nil
		case "other":
			return web.Principal{Subject: "other"}, nil
		}
		return web.Principal{}, web.ErrInvalidToken
	})
	var entered sync.Map
	var servers [2]*httptest.Server
	for i := range servers {
		limit, err := web.SharedRateLimit(func(ctx context.Context, subject string) (time.Duration, error) {
			return gates[i].Load().(admission)(ctx, subject)
		})
		check(t, err)
		handle := func(r *http.Request) (web.Response, error) {
			id := r.Header.Get("X-Request-ID")
			if _, duplicate := entered.LoadOrStore(id, i); duplicate {
				t.Errorf("duplicate admission %s", id)
			}
			if err := invoke(r.Context(), i, id); err != nil {
				t.Errorf("caller %d %s: %v", i, id, err)
				return web.Response{}, err
			}
			return web.Text(200, "ok"), nil
		}
		app, err := web.NewServer(web.Options{
			Events: event.New(), MaxJSONBytes: 1024, Exceptions: web.ExceptionChain{web.JSONExceptions(nil)},
			Global: []web.Middleware{auth, limit},
			Routes: []web.Route{{Method: "POST", Pattern: "/quote", Handle: handle}},
		})
		check(t, err)
		servers[i] = httptest.NewServer(app)
		defer servers[i].Close()
	}
	window, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	request := func(i int, id, token string) int {
		req, err := http.NewRequestWithContext(window, "POST", servers[i].URL+"/quote", nil)
		if err != nil {
			t.Error(err)
			return 0
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Request-ID", id)
		res, err := servers[i].Client().Do(req)
		if err != nil {
			t.Errorf("%s: %v", id, err)
			return 0
		}
		defer res.Body.Close()
		caller, ok := entered.LoadAndDelete(id)
		if ok != (res.StatusCode == 200) || ok && caller != i {
			t.Errorf("%s: HTTP %d from %d, handler caller %v", id, res.StatusCode, i, caller)
		}
		retry, _ := strconv.Atoi(res.Header.Get("Retry-After"))
		if res.StatusCode == 429 && (retry < 1 || retry > 450) || res.StatusCode == 503 && retry != 1 {
			t.Errorf("%s: invalid retry delay %d", id, retry)
		}
		return res.StatusCode
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	var codes [64]int
	for i := range codes {
		wg.Go(func() {
			<-start
			codes[i] = request(i%2, fmt.Sprintf("gate-%02d", i), []string{"buyer-a", "buyer-b"}[i%2])
		})
	}
	close(start)
	wg.Wait()
	counts := make(map[int]int)
	for _, code := range codes {
		counts[code]++
	}
	if counts[200] != 8 || counts[429] != 56 {
		t.Fatalf("shared admission: %v", counts)
	}
	if request(1, "gate-other", "other") != 200 {
		t.Fatal("second subject was denied")
	}
	// Lose just one caller's Redis client. Reconnect behind the same
	// HTTP handler and check both subjects against the original namespace.
	check(t, clients[0].Close())
	if request(0, "gate-down", "other") != 503 {
		t.Fatal("Redis failure did not fail closed")
	}
	connect(0)
	if request(0, "gate-still-limited", "buyer-a") != 429 || request(0, "gate-recovered", "other") != 200 {
		t.Fatal("reconnect lost the shared budget or failed to recover")
	}
	entered.Range(func(id, caller any) bool {
		t.Errorf("unexpected handler %s on caller %d", id, caller)
		return true
	})
	t.Log("64 concurrent entries across two callers: 8 admitted, 56 limited. Independent subject: 200, disconnected 503, restored 200. Original subject still limited.")
}
