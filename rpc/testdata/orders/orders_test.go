package orders

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hyperf/hf/configcenter"
	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/governance"
	"github.com/hyperf/hf/rpc"
	"github.com/hyperf/hf/telemetry"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// The response is already on the wire when the test publishes v2. Hold
// delivery to the retry loop until both consumers have applied that update.
type fault struct {
	*http.Transport
	arrived, release chan struct{}
	once             sync.Once
}

func (f *fault) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	id := req.Header.Get("X-Request-ID")
	if id != "normal" && id != "restored" {
		req.Header.Set("X-Fixture-Fail", "1")
	}
	res, err := f.Transport.RoundTrip(req)
	if id == "inflight" && err == nil && res.StatusCode == 503 {
		f.once.Do(func() { close(f.arrived) })
		select {
		case <-f.release:
		case <-req.Context().Done():
			res.Body.Close()
			return nil, req.Context().Err()
		}
	}
	return res, err
}

func TestOrders(t *testing.T) {
	endpoint := os.Getenv("M5_DISCOVERY_NACOS")
	if !regexp.MustCompile(`^http://127\.0\.0\.1:[1-9][0-9]{0,4}$`).MatchString(endpoint) {
		t.Fatal("expected isolated Nacos")
	}
	group, namespace := "orders-"+rand.Text(), "tenant-"+rand.Text()
	agent := &http.Client{Transport: &http.Transport{}, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(agent.CloseIdleConnections)
	source := configcenter.Nacos{URL: endpoint, DataID: "pricing.json", Group: group, Client: agent}
	registry, err := discovery.NewNacos(discovery.Config{Endpoint: endpoint, Group: group, Namespace: namespace, Client: agent})
	check(t, err)
	php := startProviders(t, registry, group, namespace)
	var apps [2]consumer
	var policies [2]*policy
	var records [2]account
	block := &fault{Transport: &http.Transport{}, arrived: make(chan struct{}), release: make(chan struct{})}
	for i := range apps {
		policies[i], err = newPolicy(source)
		check(t, err)
		ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
		defer stop()
		var nodes []discovery.Node
		for len(nodes) < 2 {
			nodes, err = registry.Resolve(ctx, providerService)
			check(t, err)
			if len(nodes) < 2 {
				time.Sleep(50 * time.Millisecond)
			}
		}
		// The resolver sorts by address, not by the provider's role in this test.
		// Only reorder the returned snapshot. Never add a fallback address.
		if len(nodes) != 2 {
			t.Fatalf("discovered %v", nodes)
		}
		if nodes[0].URL == php.address("B") {
			slices.Reverse(nodes)
		}
		if nodes[0].URL != php.address("A") || nodes[1].URL != php.address("B") || nodes[0].Weight != 100 || nodes[1].Weight != 100 {
			t.Fatalf("unexpected providers %v", nodes)
		}
		transport := block
		if i == 1 {
			transport = &fault{Transport: &http.Transport{}}
		}
		t.Cleanup(transport.CloseIdleConnections)
		apps[i] = consumer{policies[i], rpc.Client{Transport: transport, Timeout: 15 * time.Second, Recorder: records[i].start()}, nodes}
	}

	// Check the result immediately, then independently reconcile the PHP
	// receipts and telemetry by ID, including concurrent admission requests.
	input := order{"18446744073709551615", "1234567890123456.7890"}
	run := func(ctx context.Context, i int, app consumer, id, method, version, nodes string, want error) error {
		meta := telemetry.Meta{RequestID: id}
		if id == "unsampled" {
			meta.Traceparent = "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-00"
		}
		records[i].expect(id, method, nodes, want != nil)
		if nodes != "" {
			php.expect(id, method, nodes)
		}
		got, out, err := app.submit(telemetry.With(ctx, meta), method, input)
		if got != version || !errors.Is(err, want) || (want == nil && out != (result{input.ID, input.Amount, nodes[len(nodes)-1:]})) {
			return fmt.Errorf("%s: %s %+v %v, want %s %q %v", id, got, out, err, version, nodes, want)
		}
		t.Logf("caller=%d id=%s %s %s result=%s err=%v", i, id, method, got, out.Node, err)
		return nil
	}
	ctx := t.Context()
	if _, _, err := apps[0].submit(ctx, quote, input); !errors.Is(err, configcenter.ErrInvalid) {
		t.Fatalf("missing initial policy: %v", err)
	}
	const unavailable = rpc.HTTPError(http.StatusServiceUnavailable)
	checkPolicy(t, policies, source, func(i int, id string, write bool, version string, attempts int) {
		method := quote
		if write {
			method = reserve
		}
		if attempts == 1 {
			check(t, run(ctx, i, apps[i], id, method, version, "A", unavailable))
			return
		}
		check(t, run(ctx, i, apps[i], id, method, version, "AB", nil))
	}, func(update func()) {
		check(t, run(ctx, 0, apps[0], "normal", quote, "v1", "A", nil))
		done := make(chan error, 1)
		go func() { done <- run(ctx, 0, apps[0], "inflight", quote, "v1", "A", unavailable) }()
		defer func() { close(block.release); check(t, <-done) }()
		select {
		case <-block.arrived:
			update()
			check(t, run(ctx, 0, apps[0], "retry", quote, "v2", "AB", nil))
		case <-time.After(5 * time.Second):
			t.Fatal("missing A's in-flight 503")
		}
	})
	check(t, run(ctx, 1, apps[1], "unsampled", quote, "v2", "AB", nil))

	app := apps[0]
	app.client.Policy.Breaker, err = governance.NewBreaker(1, time.Minute)
	check(t, err)
	check(t, run(ctx, 0, app, "write", reserve, "v2", "A", unavailable))
	check(t, run(ctx, 0, app, "open", quote, "v2", "", governance.ErrOpen))
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	check(t, run(stopped, 0, apps[0], "cancel", quote, "v2", "", context.Canceled))
	app = apps[0]
	app.nodes = nil
	check(t, run(ctx, 0, app, "empty", quote, "v2", "", discovery.ErrNoNodes))
	app = apps[1]
	app.client.Policy.Bucket, err = governance.NewBucket(0.001, 1)
	check(t, err)
	check(t, run(ctx, 1, app, "attempt-limit", quote, "v2", "A", governance.ErrLimited))

	checkAdmission(t, func(ctx context.Context, i int, id string) error {
		return run(ctx, i, apps[i], id, quote, "v2", "AB", nil)
	})
	check(t, run(ctx, 0, apps[0], "restored", quote, "v2", "A", nil))
	// 33 calls reach PHP. An open circuit, pre-cancelled context and
	// empty pool each produce one logical call with zero attempts.
	if n := len(records[0].want) + len(records[1].want); n != 36 {
		t.Errorf("got %d logical calls, want 36", n)
	}
	for i := range records {
		records[i].verify(t, i, apps[i].client.Recorder)
	}
}
