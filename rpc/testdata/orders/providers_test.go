package orders

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hyperf/hf/discovery"
)

type receipt struct {
	ID, Method string
	At         int64
	node       string
}

type route struct{ method, nodes string }

type providers struct {
	t         *testing.T
	addresses map[string]string
	got       []receipt
	mu        sync.Mutex
	want      map[string]route
}

func (p *providers) address(node string) string { return p.addresses[node] }

func (p *providers) expect(id, method, nodes string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.want[id]; ok || id == "" {
		p.t.Errorf("duplicate or empty request ID %q", id)
	}
	p.want[id] = route{method, nodes}
}

// Both local PHP processes use the same host's monotonic clock. Replay
// receipts per request so concurrent requests need no total ordering.
func (p *providers) verify() {
	p.mu.Lock()
	defer p.mu.Unlock()
	slices.SortFunc(p.got, func(a, b receipt) int { return cmp.Compare(a.At, b.At) })
	seen := make(map[string]string)
	var a, b int
	for _, r := range p.got {
		want, ok := p.want[r.ID]
		if !ok || want.method != r.Method || r.At <= 0 {
			p.t.Errorf("unexpected PHP receipt %+v", r)
		}
		seen[r.ID] += r.node
		if r.node == "A" {
			a++
		} else if r.node == "B" {
			b++
		}
	}
	for id, want := range p.want {
		if seen[id] != want.nodes {
			p.t.Errorf("%s %s reached %q, want %q", id, want.method, seen[id], want.nodes)
		}
	}
	// An omitted scenario must fail even if its expectations disappeared too.
	if len(seen) != 33 || a != 33 || b != 24 {
		p.t.Errorf("PHP received %d distinct IDs with A=%d B=%d, want 33 IDs and 33/24", len(seen), a, b)
	}
	p.t.Logf("PHP handlers received %d calls (A=%d B=%d): %v", len(p.got), a, b, seen)
}

const providerService = "PricingService"

func startProviders(t *testing.T, registry *discovery.Nacos, group, namespace string) *providers {
	t.Helper()
	origin := os.Getenv("M5_DISCOVERY_NACOS")
	php := filepath.Join(os.Getenv("HYPERF_PHP_HOME"), "bin", "php")
	script := os.Getenv("HF_PRICING_PHP")
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || !filepath.IsAbs(php) || !filepath.IsAbs(script) {
		t.Fatal("expected loopback Nacos and absolute PHP paths")
	}
	p := &providers{t: t, addresses: make(map[string]string), want: make(map[string]route)}
	t.Cleanup(p.verify)
	t.Cleanup(func() {
		// The catalog also includes unhealthy and disabled instances that
		// would be invisible to a healthy-only Resolve.
		q := url.Values{
			"serviceName": {providerService}, "groupName": {group}, "namespaceId": {namespace},
			"clusterName": {"DEFAULT"}, "pageNo": {"1"}, "pageSize": {"10"},
		}
		agent := &http.Client{
			Timeout:       3 * time.Second,
			Transport:     &http.Transport{DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		deadline := time.Now().Add(3 * time.Second)
		for {
			res, err := agent.Get(origin + "/nacos/v1/ns/catalog/instances?" + q.Encode())
			check(t, err)
			var catalog struct {
				Count *int
				List  []json.RawMessage
			}
			err = json.NewDecoder(res.Body).Decode(&catalog)
			res.Body.Close()
			check(t, err)
			if res.StatusCode != 200 || catalog.Count == nil || catalog.List == nil || *catalog.Count != len(catalog.List) {
				t.Fatalf("invalid catalog: %s %+v", res.Status, catalog)
			}
			if len(catalog.List) == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("Nacos after withdrawal: %+v", catalog)
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
	for _, node := range []string{"A", "B"} {
		id := "orders-" + node + "-" + rand.Text()
		ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
		t.Cleanup(cancel)
		cmd := exec.CommandContext(ctx, php, "-d", "swoole.use_shortname=Off",
			script, "orders", origin, providerService, group, namespace, node, id)
		cmd.WaitDelay = time.Second
		var log bytes.Buffer
		cmd.Stderr = &log
		in, err := cmd.StdinPipe()
		check(t, err)
		out, err := cmd.StdoutPipe()
		check(t, err)
		check(t, cmd.Start())
		decoder := json.NewDecoder(out)
		var ready struct{ Port int }
		t.Cleanup(func() {
			timer := time.AfterFunc(5*time.Second, cancel)
			defer timer.Stop()
			_, _ = io.WriteString(in, "quit\n")
			in.Close()
			var report struct {
				Node  string
				Port  int
				Calls []receipt
			}
			readErr := decoder.Decode(&report)
			extra := decoder.Decode(new(any))
			if err := cmd.Wait(); err != nil || readErr != nil || extra != io.EOF || log.Len() != 0 || report.Node != node || report.Port != ready.Port || report.Calls == nil {
				t.Errorf("PHP %s: exit=%v read=%v extra=%v report=%+v stderr=%s", node, err, readErr, extra, report, log.String())
			}
			for _, call := range report.Calls {
				call.node = node
				p.got = append(p.got, call)
			}
			// Stop the PHP heartbeat before withdrawing this address.
			if addr := p.address(node); addr != "" {
				cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
				defer stop()
				check(t, registry.Deregister(cleanup, discovery.Instance{Service: providerService, ID: id, Node: discovery.Node{URL: addr}}))
			}
		})
		start := time.AfterFunc(10*time.Second, cancel)
		err = decoder.Decode(&ready)
		start.Stop()
		if err != nil || ready.Port < 1 || ready.Port > 65535 {
			t.Fatalf("PHP %s startup: %+v %v", node, ready, err)
		}
		p.addresses[node] = fmt.Sprintf("http://127.0.0.1:%d", ready.Port)
	}
	return p
}
