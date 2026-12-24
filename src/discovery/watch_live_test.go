package discovery

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func awaitMembers(t *testing.T, ctx context.Context, pool *Pool, want ...Node) {
	t.Helper()
	ordered(want)
	for {
		pool.mu.Lock()
		seen := slices.Clone(pool.nodes)
		pool.mu.Unlock()
		if slices.Equal(seen, want) {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("members got %v want %v", seen, want)
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func TestLiveConsulWatch(t *testing.T) {
	endpoint := env(t, "M5_DISCOVERY_CONSUL")
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	var blocked atomic.Int32
	httpClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Get("index") != "" && req.URL.Query().Get("wait") == "2s" {
			blocked.Add(1)
		}
		return http.DefaultTransport.RoundTrip(req)
	})}
	c, err := NewConsul(Config{Endpoint: endpoint, Client: httpClient})
	require(t, err)
	primary := httptest.NewServer(http.NotFoundHandler())
	defer primary.Close()
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	a := Instance{"hf-watch", "hf-watch-a", Node{primary.URL + "/rpc", 2}}
	b := Instance{"hf-watch", "hf-watch-b", Node{other.URL + "/rpc", 1}}
	pool := New()
	require(t, pool.Replace([]Node{{"http://old:8080", 1}}))
	done := make(chan error, 1)
	watch, stop := context.WithCancel(ctx)
	go func() {
		done <- c.Watch(watch, a.Service, pool, 2*time.Second, func(err error) { t.Errorf("watch: %v", err) })
	}()
	t.Cleanup(func() {
		stop()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Error("watch did not cancel", err)
		}
	})
	awaitMembers(t, ctx, pool)
	regA, err := RegisterScoped(ctx, c, a)
	require(t, err)
	defer regA.Close()
	awaitMembers(t, ctx, pool, a.Node)
	regB, err := RegisterScoped(ctx, c, b)
	require(t, err)
	defer regB.Close()
	awaitMembers(t, ctx, pool, a.Node, b.Node)
	var hits int
	for range 3 {
		n, err := pool.Next()
		require(t, err)
		if n == a.Node {
			hits++
		}
	}
	if hits != 2 {
		t.Fatalf("expected 2:1 routing, got %d/3", hits)
	}
	// Health failure removes the node without deregistering its instance.
	primary.Close()
	awaitMembers(t, ctx, pool, b.Node)
	for range 2 {
		if n, err := pool.Next(); err != nil || n != b.Node {
			t.Fatal(n, err)
		}
	}
	require(t, regA.Close())
	require(t, regB.Close())
	awaitMembers(t, ctx, pool)
	if _, err := pool.Next(); !errors.Is(err, ErrNoNodes) || blocked.Load() == 0 {
		t.Fatal("missing empty health set or blocking query", err)
	}
	stop()
	t.Log("Consul indexed watch: empty -> A -> A+B (2:1) -> B after TCP failure -> empty after graceful withdrawal")
}

// Forward the actual heartbeat and observe completion before cancellation.
type observedNacos struct {
	*Nacos
	beat chan error
}

func (r *observedNacos) Heartbeat(ctx context.Context, v Instance) error {
	err := r.Nacos.Heartbeat(ctx, v)
	select {
	case r.beat <- err:
	default:
	}
	return err
}

func TestLiveNacosRegistration(t *testing.T) {
	n, err := NewNacos(Config{Endpoint: env(t, "M5_DISCOVERY_NACOS"), Group: "HF_WATCH"})
	require(t, err)
	registry := &observedNacos{n, make(chan error, 1)}
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	instance := Instance{"checkout", "checkout-scoped", Node{srv.URL + "/rpc", 1}}
	scope, cancel := context.WithCancel(ctx)
	defer cancel()
	reg, err := RegisterScoped(scope, registry, instance)
	require(t, err)
	defer reg.Close()
	eventually(t, ctx, n, Node{instance.Node.URL, 100})
	select {
	case err := <-registry.beat:
		require(t, err)
	case <-ctx.Done():
		t.Fatal("missing heartbeat")
	}
	cancel()
	select {
	case <-reg.Done():
	case <-ctx.Done():
		t.Fatal("withdrawal did not finish")
	}
	require(t, reg.Close())
	eventually(t, ctx, n)
	t.Log("Nacos scoped registration: healthy -> real heartbeat -> parent canceled -> withdrawn -> empty")
}
