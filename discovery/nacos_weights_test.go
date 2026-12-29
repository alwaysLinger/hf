package discovery

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestHyperfNacosWeights compares the catalog, both v1 list views and the
// actual drivers. A negative expected weight means that the driver omits
// the host. PHP can return a node with a literal zero weight.
func TestHyperfNacosWeights(t *testing.T) {
	if os.Getenv("HF_NACOS_INTEROP") != "1" {
		t.Skip("requires isolated Nacos 1.4.7 and PHP Hyperf")
	}
	cfg := Config{Endpoint: env(t, "M5_DISCOVERY_NACOS"), Group: "HF_WEIGHT", Namespace: "hf-weights"}
	r, err := NewNacos(cfg)
	require(t, err)
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	service := "weights-" + rand.Text()
	const protocol = "jsonrpc-http"
	cases := []struct {
		input, stored       float64
		protocol            string
		enabled, healthy    bool
		goWeight, phpWeight int
	}{
		{3, 3, protocol, true, true, 300, 300},
		{1, 1, protocol, true, true, 100, 100},
		{0, 0, protocol, true, true, -1, 0},
		{0.004, 0.01, protocol, true, true, 1, 1},
		{0.016, 0.016, protocol, true, true, 2, 1},
		{1.239, 1.239, protocol, true, true, 124, 123},
		{2, 2, "grpc", true, true, -1, 200},
		{4, 4, protocol, false, true, -1, -1},
		{5, 5, protocol, true, false, -1, -1},
	}
	// Assign the heavier endpoint the first URL in Go's sorted snapshot
	// so ties are deterministic even though the registry shuffles hosts.
	type peer struct {
		url  string
		port int
		hits *atomic.Int32
	}
	var peers []peer
	for range cases {
		hits := new(atomic.Int32)
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			hits.Add(1)
			if req.URL.Path != "/rpc" {
				t.Errorf("unexpected request path %s", req.URL.Path)
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		t.Cleanup(s.Close)
		peers = append(peers, peer{s.URL + "/rpc", s.Listener.Addr().(*net.TCPAddr).Port, hits})
	}
	slices.SortFunc(peers, func(a, b peer) int { return strings.Compare(a.url, b.url) })

	active := make(map[int]url.Values)
	defer func() {
		// Also withdraw disabled and unhealthy instances on a failed assertion.
		cleanup, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		for _, q := range active {
			if _, err := r.request(cleanup, "DELETE", prefix, q, nil); err != nil {
				t.Error("cleanup", err)
			}
		}
	}()
	change := func(i int, method string) {
		t.Helper()
		tc := cases[i]
		q := r.params(service)
		q.Set("ip", "127.0.0.1")
		q.Set("port", strconv.Itoa(peers[i].port))
		q.Set("ephemeral", "true")
		if method == "POST" {
			q.Set("enabled", strconv.FormatBool(tc.enabled))
			q.Set("healthy", strconv.FormatBool(tc.healthy))
			q.Set("weight", strconv.FormatFloat(tc.input, 'f', -1, 64))
			q.Set("metadata", string(marshal(map[string]string{"protocol": tc.protocol, "path": "/rpc"})))
			active[i] = q
		}
		raw, err := r.request(ctx, method, prefix, q, nil)
		require(t, err)
		if strings.TrimSpace(string(raw)) != "ok" {
			t.Fatalf("%s instance %d: %s", method, i, raw)
		}
		if method == "DELETE" {
			delete(active, i)
		}
	}
	wantPHP := make(map[int]int)
	var wantGo []Node
	for i, tc := range cases {
		change(i, "POST")
		if tc.goWeight >= 0 {
			wantGo = append(wantGo, Node{peers[i].url, tc.goWeight})
		}
		if tc.phpWeight >= 0 {
			wantPHP[peers[i].port] = tc.phpWeight
		}
	}

	// No heartbeat is needed. Bound convergence well below the 15s
	// expiration so that a missing record cannot pass by aging out.
	checkView := func(view string) {
		t.Helper()
		path := prefix + "/list"
		q := r.params(service)
		if view == "catalog" {
			path = nacosCatalog + "instances"
			q.Set("pageNo", "1")
			q.Set("pageSize", "100")
			q.Set("clusterName", "DEFAULT")
		} else if view == "healthy" {
			q.Set("healthyOnly", "true")
		}
		want := make(map[int]int)
		for i := range active {
			tc := cases[i]
			if view == "catalog" || tc.enabled && (view != "healthy" || tc.healthy) {
				want[peers[i].port] = i
			}
		}
		type host struct {
			IP               string
			Port             int
			Weight           *float64
			Enabled, Healthy *bool
			Metadata         struct{ Protocol string }
		}
		until := time.Now().Add(3 * time.Second)
		for {
			raw, err := r.request(ctx, "GET", path, q, nil)
			require(t, err)
			var reply struct{ List, Hosts []host }
			require(t, json.Unmarshal(raw, &reply))
			rows := reply.Hosts
			if view == "catalog" {
				rows = reply.List
			}
			if rows != nil && len(rows) == len(want) {
				for _, row := range rows {
					i, ok := want[row.Port]
					tc := cases[i]
					if !ok || row.IP != "127.0.0.1" || row.Weight == nil || *row.Weight != tc.stored ||
						row.Healthy == nil || *row.Healthy != tc.healthy || row.Enabled == nil || *row.Enabled != tc.enabled ||
						row.Metadata.Protocol != tc.protocol {
						t.Fatalf("%s instance %d: %s", view, i, raw)
					}
					delete(want, row.Port)
				}
				return
			}
			if time.Now().After(until) {
				t.Fatalf("%s expected %d rows, received %s", view, len(want), raw)
			}
			time.Sleep(30 * time.Millisecond)
		}
	}
	checkView("catalog")
	checkView("list")
	checkView("healthy")
	got, err := r.Resolve(ctx, service)
	require(t, err)
	if !slices.Equal(got, wantGo) {
		t.Fatalf("Go Resolve: %+v, expected %+v", got, wantGo)
	}
	if php := phpNacosWeights(t, ctx, cfg, service); !maps.Equal(php, wantPHP) {
		t.Fatalf("PHP getNodes: %+v, expected %+v", php, wantPHP)
	}
	t.Log("9 catalog rows, 8 default hosts, 7 healthy hosts. Disabled hidden by Nacos, unhealthy omitted by both drivers.")
	t.Log("Nacos 0.004 -> 0.01. Go/PHP 0.016 -> 2/1, 1.239 -> 124/123. Only PHP retains zero and grpc in this service.")

	// Use real HTTP receipts to distinguish a chosen URL from an actual
	// delivery. The PHP suite independently exercises ServiceClient.
	for i := 2; i < len(cases); i++ {
		change(i, "DELETE")
	}
	pool := New()
	deliver := func(want string) {
		t.Helper()
		checkView("healthy")
		require(t, pool.Refresh(ctx, r, service))
		var order string
		for range len(want) {
			node, err := pool.Next()
			require(t, err)
			switch node {
			case wantGo[0]:
				order += "A"
			case wantGo[1]:
				order += "B"
			default:
				t.Fatal("unexpected selection", node)
			}
			req, err := http.NewRequestWithContext(ctx, "POST", node.URL, nil)
			require(t, err)
			res, err := r.client.Do(req)
			require(t, err)
			require(t, res.Body.Close())
			if res.StatusCode != http.StatusNoContent {
				t.Fatal(res.Status)
			}
		}
		a, b := peers[0].hits.Swap(0), peers[1].hits.Swap(0)
		if order != want || int(a) != strings.Count(want, "A") || int(b) != strings.Count(want, "B") {
			t.Fatalf("expected %s, got %s A=%d B=%d", want, order, a, b)
		}
		t.Logf("Go smooth weighted round robin %s, HTTP receipts A=%d B=%d", order, a, b)
	}
	deliver("AABAAABA")
	change(0, "DELETE")
	deliver("BBBB")
	change(0, "POST")
	deliver("AABAAABA")
	change(0, "DELETE")
	change(1, "DELETE")
	checkView("catalog")
}

func phpNacosWeights(t *testing.T, ctx context.Context, cfg Config, service string) map[int]int {
	t.Helper()
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) || !filepath.IsAbs(os.Getenv("HF_RPC_VENDOR")) {
		t.Fatal("expected absolute PHP runtime and dependency paths")
	}
	cmd := exec.CommandContext(ctx, filepath.Join(home, "bin/php"), "-d", "swoole.use_shortname=Off",
		"../rpc/testdata/nacos.php", "nodes", cfg.Endpoint, service, cfg.Group, cfg.Namespace)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("PHP NacosDriver: %v %s", err, raw)
	}
	var nodes []struct {
		Host   string
		Port   int
		Weight *int
	}
	require(t, json.Unmarshal(raw, &nodes))
	weights := make(map[int]int)
	for _, node := range nodes {
		if _, duplicate := weights[node.Port]; duplicate || node.Host != "127.0.0.1" || node.Weight == nil {
			t.Fatalf("invalid NacosDriver response: %s", raw)
		}
		weights[node.Port] = *node.Weight
	}
	return weights
}
