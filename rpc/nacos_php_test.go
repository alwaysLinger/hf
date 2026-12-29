package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/telemetry"
)

type nacosFixture struct {
	*registryFixture
	group, namespace string
}

type providerState struct {
	port    int
	weight  float64
	healthy bool
}

// /instance/list filters disabled nodes and may apply protection thresholds.
// Observe the underlying catalog independently, including unhealthy instances.
func (f nacosFixture) catalog() (map[string]providerState, map[string]int64) {
	query := url.Values{
		"namespaceId": {f.namespace}, "groupName": {f.group}, "serviceName": {pricingService},
		"pageNo": {"1"}, "pageSize": {"100"}, "clusterName": {"DEFAULT"},
	}
	var result struct {
		Count *int
		List  []struct {
			IP, ServiceName, ClusterName string
			Port                         int
			Weight                       float64
			Healthy, Enabled, Ephemeral  bool
			LastBeat                     int64
			Metadata                     map[string]string
		}
	}
	f.get("/nacos/v1/ns/catalog/instances?"+query.Encode(), &result)
	if result.Count == nil || result.List == nil || *result.Count != len(result.List) {
		f.t.Fatalf("incomplete Nacos catalog: %+v", result)
	}
	states := make(map[string]providerState)
	beats := make(map[string]int64)
	for _, s := range result.List {
		id := s.Metadata["id"]
		if s.IP != "127.0.0.1" || s.Port < 1 || s.Port > 65535 || s.ServiceName != f.group+"@@"+pricingService || s.ClusterName != "DEFAULT" ||
			!s.Enabled || !s.Ephemeral || s.Metadata["protocol"] != "jsonrpc-http" || !strings.HasSuffix(id, "-"+f.suffix) || s.LastBeat <= 0 || beats[id] != 0 {
			f.t.Fatalf("unexpected Nacos registration %+v", s)
		}
		states[id] = providerState{s.Port, s.Weight, s.Healthy}
		beats[id] = s.LastBeat
	}
	return states, beats
}

func (f nacosFixture) await(want map[string]providerState, beatID string, after int64) int64 {
	f.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for _, s := range want {
		if !s.healthy {
			deadline = time.Now().Add(25 * time.Second)
		}
	}
	for {
		got, beats := f.catalog()
		if maps.Equal(got, want) && (beatID == "" || beats[beatID] > after) {
			f.t.Logf("Nacos namespace=%s group=%s service=%s jsonrpc-http %+v lastBeat=%v", f.namespace, f.group, pricingService, got, beats)
			return beats[beatID]
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("Nacos: got %+v vs %+v, lastBeat=%v, waiting for %s > %d", got, want, beats, beatID, after)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (f nacosFixture) driver(client *http.Client) *discovery.Nacos {
	n, err := discovery.NewNacos(discovery.Config{Endpoint: f.origin, Group: f.group, Namespace: f.namespace, Client: client})
	f.check(err)
	return n
}

func (f nacosFixture) command(ctx context.Context, mode string, args ...string) *exec.Cmd {
	prefix := []string{"-d", "swoole.use_shortname=Off", "testdata/nacos.php", mode, f.origin, pricingService, f.group, f.namespace}
	cmd := exec.CommandContext(ctx, f.php, append(prefix, args...)...)
	cmd.WaitDelay = time.Second
	return cmd
}

func (f nacosFixture) register(client *http.Client, id string, host *httptest.Server, weight int) func() {
	ctx, cancel := context.WithCancel(f.t.Context())
	f.t.Cleanup(cancel)
	v := discovery.Instance{Service: pricingService, ID: id, Node: discovery.Node{URL: host.URL, Weight: weight}}
	reg, err := discovery.RegisterGroup(ctx, f.driver(client), []discovery.Instance{v})
	f.check(err)
	stop := sync.OnceFunc(func() {
		cancel()
		select {
		case <-reg.Done():
			f.check(reg.Close())
		case <-time.After(6 * time.Second):
			f.t.Fatal("Nacos withdrawal timed out")
		}
	})
	f.t.Cleanup(stop)
	return stop
}

func newNacosFixture(t *testing.T) nacosFixture {
	base := newRegistryFixture(t, "HF_NACOS_INTEROP", "M5_DISCOVERY_NACOS")
	primary := nacosFixture{base, base.key("quotes"), base.key("tenant")}
	// Both controls are healthy, serve the same name and use the same
	// protocol. Only the group or the namespace differs.
	for _, other := range []nacosFixture{
		{base, base.key("other"), primary.namespace},
		{base, primary.group, base.key("other")},
	} {
		host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("crossed Nacos scope: %s/%s %s", other.namespace, other.group, r.URL)
			w.WriteHeader(http.StatusForbidden)
		}))
		t.Cleanup(host.Close)
		t.Cleanup(func() { other.await(nil, "", 0) })
		id := base.key("control")
		other.register(nil, id, host, 1)
		other.await(map[string]providerState{id: {host.Listener.Addr().(*net.TCPAddr).Port, 1, true}}, "", 0)
	}
	t.Cleanup(func() { primary.await(nil, "", 0) })
	return primary
}

// Hold the actual first heartbeat until the real server marks A unhealthy.
// Once released it and all following requests reach Nacos unmodified.
type pausedBeat struct {
	http.RoundTripper
	resume   chan struct{}
	attempts atomic.Int32
}

func (b *pausedBeat) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/nacos/v1/ns/instance/beat" {
		b.attempts.Add(1)
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-b.resume:
		}
	}
	return b.RoundTripper.RoundTrip(r)
}

type nacosReceipts struct {
	mu  sync.Mutex
	ids []string
}

func (r *nacosReceipts) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := r.ids
	r.ids = nil
	return ids
}

func (r *nacosReceipts) handler(t *testing.T, node string) func(context.Context, pricingQuote) (pricingResult, error) {
	return func(ctx context.Context, p pricingQuote) (pricingResult, error) {
		if p != (pricingQuote{pricingOrder, pricingAmount}) {
			t.Errorf("unexpected quote %+v", p)
		}
		r.mu.Lock()
		r.ids = append(r.ids, node+":"+telemetry.Current(ctx).RequestID)
		r.mu.Unlock()
		return pricingResult{p.ID, p.Amount, node}, nil
	}
}

func (r *nacosReceipts) provider(f nacosFixture, node string, weight int, client *http.Client) (int, func()) {
	t := f.t
	srv, err := NewServer(3*time.Second, nil)
	f.check(err)
	f.check(Register(srv, pricingMethod, r.handler(t, node)))
	host := httptest.NewServer(srv)
	t.Cleanup(host.Close)
	stop := f.register(client, f.key(node), host, weight)
	return host.Listener.Addr().(*net.TCPAddr).Port, stop
}

func TestHyperfNacosClient(t *testing.T) {
	f := newNacosFixture(t)
	var receipts nacosReceipts
	gate := &pausedBeat{RoundTripper: f.agent.Transport, resume: make(chan struct{})}
	a, stop := receipts.provider(f, "A", 3, &http.Client{Transport: gate, Timeout: 40 * time.Second})
	b, _ := receipts.provider(f, "B", 1, nil)
	aid, bid := f.key("A"), f.key("B")
	states := map[string]providerState{aid: {a, 3, true}, bid: {b, 1, true}}
	// Each phase constructs a new PHP client. Do not assume catalog order:
	// Hyperf weighted round robin starts at index 1 for a two-node list.
	call := func(both bool) {
		t.Helper()
		count := 2
		if both {
			count = 8
		}
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		out, err := f.command(ctx, "client", strconv.Itoa(count)).CombinedOutput()
		var report struct {
			Nodes, IDs     []string
			Ports, Weights []int
		}
		if err != nil || json.Unmarshal(out, &report) != nil || len(report.Nodes) != count || len(report.IDs) != count {
			t.Fatalf("PHP client: %v %s", err, out)
		}
		order, ports, weights := "BB", []int{b}, []int{100}
		if both {
			if slices.Equal(report.Ports, []int{a, b}) {
				order, ports, weights = "BAAABAAA", []int{a, b}, []int{300, 100}
			} else {
				order, ports, weights = "AAABAAAB", []int{b, a}, []int{100, 300}
			}
		}
		if !slices.Equal(report.Ports, ports) || !slices.Equal(report.Weights, weights) || strings.Join(report.Nodes, "") != order {
			t.Fatalf("expected %s ports=%v weights=%v, got %+v", order, ports, weights, report)
		}
		var want []string
		for i, node := range report.Nodes {
			id := "php-" + strconv.Itoa(i+1)
			if report.IDs[i] != id {
				t.Fatalf("unexpected request %q", report.IDs[i])
			}
			want = append(want, node+":"+id)
		}
		received := receipts.take()
		if !slices.Equal(received, want) {
			t.Fatalf("received %v want %v", received, want)
		}
		t.Logf("PHP weights=%v ports=%v sequence=%s A=%d B=%d received=%v", weights, ports, order, strings.Count(order, "A"), strings.Count(order, "B"), received)
	}
	first := f.await(states, aid, 0)
	call(true)
	states[aid] = providerState{a, 3, false}
	f.await(states, "", 0)
	if gate.attempts.Load() != 1 {
		t.Fatal("missing paused heartbeat")
	}
	call(false)
	close(gate.resume)
	states[aid] = providerState{a, 3, true}
	f.await(states, aid, first)
	call(true)
	stop()
	attempts := gate.attempts.Load()
	delete(states, aid)
	// Observe another actual heartbeat on B after A's completion.
	prev := f.await(states, bid, 0)
	f.await(states, bid, prev)
	if gate.attempts.Load() != attempts {
		t.Fatal("heartbeat after cancellation")
	}
}

func TestHyperfNacosServer(t *testing.T) {
	f := newNacosFixture(t)
	driver := f.driver(nil)
	id := f.key("php-A")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
	t.Cleanup(cancel)
	var port int
	// Stop the PHP heartbeat before removing its registration. In Nacos
	// identity includes the address, so also verify the per-run metadata.
	t.Cleanup(func() {
		entries, _ := f.catalog()
		s, ok := entries[id]
		if !ok || (port != 0 && port != s.port) {
			t.Errorf("missing or replaced PHP provider %+v", entries)
			return
		}
		cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		f.check(driver.Deregister(cleanup, discovery.Instance{Service: pricingService, ID: id, Node: discovery.Node{URL: fmt.Sprintf("http://127.0.0.1:%d", s.port)}}))
	})
	ready := f.startPHP(f.command(ctx, "server", "A", id), "A")
	port = ready()
	states := map[string]providerState{id: {port, 1, true}}
	first := f.await(states, id, 0)
	f.await(states, id, first)
	pool := discovery.New()
	f.check(pool.Refresh(t.Context(), driver, pricingService))
	node, err := pool.Next()
	f.check(err)
	if pool.Len() != 1 || node.URL != fmt.Sprintf("http://127.0.0.1:%d", port) || node.Weight != 100 {
		t.Fatalf("wrong PHP provider %+v", node)
	}
	client := &Client{Transport: f.agent.Transport, Timeout: 3 * time.Second}
	call := func(id, order string) (pricingResult, error) {
		ctx := telemetry.With(t.Context(), telemetry.Meta{RequestID: id})
		return InvokeWithPool[pricingQuote, pricingResult](ctx, client, pricingMethod, pricingQuote{order, pricingAmount}, true, pool, nil)
	}
	got, err := call("go-A-1", pricingOrder)
	if err != nil || got != (pricingResult{pricingOrder, pricingAmount, "A"}) {
		t.Fatalf("quote %+v: %v", got, err)
	}
	_, err = call("go-A-2", "404")
	var remote *Error
	if !errors.As(err, &remote) || remote.Code != -32000 || remote.Message != "Order missing" {
		t.Fatalf("unexpected business error: %v", err)
	}
	t.Logf("Go client %+v received %+v and %v", node, got, remote)
}
