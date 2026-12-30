package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/telemetry"
)

type consulFixture struct {
	*registryFixture
	registry *discovery.Consul
	badPort  int
}

// Check even critical and wrong-protocol registrations, including after the
// test context has been cancelled. A passing-only lookup cannot prove cleanup.
func (f *consulFixture) checkEmpty() {
	var entries map[string]struct{ Service string }
	f.get("/v1/agent/services", &entries)
	if entries == nil {
		f.t.Fatal("invalid agent service list")
	}
	for id, entry := range entries {
		if entry.Service == pricingService {
			f.t.Fatalf("unexpected registration %s", id)
		}
	}
}

// An empty healthy set alone cannot distinguish an unready instance
// from a withdrawn one. Always include the two control registrations.
func (f *consulFixture) awaitControls() {
	f.t.Helper()
	f.await("", 0, "", "")
}

func (f *consulFixture) await(id string, port int, kind, status string) {
	f.t.Helper()
	type record struct {
		port                    int
		protocol, check, status string
	}
	want := map[string]record{
		"php-bad": {f.badPort, "jsonrpc-http", "http", "critical"},
		"go-tcp":  {f.badPort, "multiplex.default", "tcp", "passing"},
	}
	if id != "" {
		want[id] = record{port, "jsonrpc-http", kind, status}
	}
	deadline := time.Now().Add(12 * time.Second)
	for {
		var entries []struct {
			Service struct {
				ID, Address string
				Port        int
				Meta        map[string]string
			}
			Checks []struct{ ServiceID, Type, Status string }
		}
		f.get("/v1/health/service/"+pricingService, &entries)
		got := make(map[string]record)
		for _, entry := range entries {
			s := entry.Service
			if s.Address != "127.0.0.1" || s.Port < 1 || s.Port > 65535 || !strings.HasSuffix(s.ID, "-"+f.suffix) {
				f.t.Fatalf("unexpected Consul entry %+v", s)
			}
			for _, c := range entry.Checks {
				if c.ServiceID == s.ID {
					got[strings.TrimSuffix(s.ID, "-"+f.suffix)] = record{s.Port, s.Meta["Protocol"], c.Type, c.Status}
				}
			}
		}
		if len(entries) == len(want) && maps.Equal(got, want) {
			f.t.Logf("Consul %s: %+v", pricingService, got)
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("Consul got %+v want %+v", got, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (f *consulFixture) command(ctx context.Context, role, node string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, f.php, "-d", "swoole.use_shortname=Off", "testdata/consul.php", role, f.origin, pricingService, node)
	cmd.WaitDelay = time.Second
	return cmd
}

// Keep withdrawn servers listening through the empty and recovery phases.
// Their final handler logs must contain no extra requests.
func (f *consulFixture) server(node string) (int, func()) {
	t := f.t
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 50*time.Second)
	t.Cleanup(cancel)
	cmd := f.command(ctx, "server", node)
	id := f.key("php-" + node)
	cmd.Args = append(cmd.Args, id)
	ready := f.startPHP(cmd, node)
	var port int
	withdraw := sync.OnceFunc(func() { f.withdraw(id, port) })
	t.Cleanup(withdraw)
	port = ready()
	return port, withdraw
}

func (f *consulFixture) withdraw(id string, port int) {
	var s struct {
		ID, Service, Address string
		Port                 int
		Meta                 map[string]string
	}
	f.get("/v1/agent/service/"+id, &s)
	if s.ID != id || s.Service != pricingService || s.Address != "127.0.0.1" || s.Meta["Protocol"] != "jsonrpc-http" || (port != 0 && s.Port != port) {
		f.t.Errorf("refusing to withdraw unexpected Consul registration %+v", s)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := f.registry.Deregister(ctx, discovery.Instance{ID: id}); err != nil {
		f.t.Errorf("withdraw PHP %s: %v", id, err)
	}
}

func newConsulFixture(t *testing.T) *consulFixture {
	t.Helper()
	base := newRegistryFixture(t, "HF_CONSUL_INTEROP", "M5_DISCOVERY_CONSUL")
	origin, agent := base.origin, base.agent
	r, err := discovery.NewConsul(discovery.Config{Endpoint: origin})
	f := &consulFixture{registryFixture: base, registry: r}
	f.check(err)
	var self struct{ Config struct{ NodeName string } }
	f.get("/v1/agent/self", &self)
	if self.Config.NodeName != "hf-m5" {
		t.Fatal("requires the isolated Consul fixture")
	}
	f.checkEmpty()
	t.Cleanup(f.checkEmpty)

	// The same listener is reachable over TCP but answers GET / with 503.
	// Neither the passing multiplex registration nor the critical HTTP
	// registration may receive a single JSON-RPC request.
	f.badPort, _ = f.server("bad")
	url := fmt.Sprintf("http://127.0.0.1:%d", f.badPort)
	req, err := http.NewRequestWithContext(t.Context(), "GET", url+"/", nil)
	f.check(err)
	req.Header.Set("User-Agent", "Consul Health Check")
	res, err := agent.Do(req)
	f.check(err)
	res.Body.Close()
	if res.StatusCode != 503 {
		t.Fatal(res.Status)
	}
	other, err := discovery.NewConsul(discovery.Config{Endpoint: origin, Protocol: "multiplex.default"})
	f.check(err)
	tcp := discovery.Instance{Service: pricingService, ID: f.key("go-tcp"), Node: discovery.Node{URL: url}}
	reg, err := discovery.RegisterGroup(t.Context(), other, []discovery.Instance{tcp})
	f.check(err)
	t.Cleanup(func() { f.check(reg.Close()) })
	f.awaitControls()
	return f
}

func TestHyperfConsulClient(t *testing.T) {
	f := newConsulFixture(t)
	var unready, refusedProbe atomic.Bool
	// Match the ids generated by PHP to the individual HTTP requests, including
	// the refusal which never reaches a handler or echoes its JSON-RPC id.
	var requests sync.Map // JSON-RPC id -> node and trace request id
	start := func(node string) (int, func()) {
		srv, err := NewServer(3*time.Second, nil)
		f.check(err)
		var calls atomic.Int32
		f.check(Register(srv, pricingMethod, func(ctx context.Context, p pricingQuote) (pricingResult, error) {
			n := calls.Add(1)
			id := telemetry.Current(ctx).RequestID
			wantID := pricingOrder
			if n == 2 {
				wantID = "404"
			}
			if n > 2 || id != fmt.Sprintf("php-%s-%d", node, n) || p != (pricingQuote{wantID, pricingAmount}) {
				t.Errorf("Go %s call %d: %s %+v", node, n, id, p)
			}
			t.Logf("Go %s received request=%s %+v", node, id, p)
			if p.ID == "404" {
				if node == "A" {
					// Start draining in an admitted call. Its business error must
					// still arrive before the next request gets an HTTP refusal.
					srv.BeginHTTPDrain()
				}
				return pricingResult{}, &Error{Code: 404, Message: "Order missing"}
			}
			return pricingResult{p.ID, p.Amount, node}, nil
		}))
		mux := http.NewServeMux()
		registry := f.registry
		if node == "A" {
			registry, err = discovery.NewConsulWithHTTPCheck(discovery.Config{Endpoint: f.origin}, "/readyz")
			f.check(err)
			mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
				if unready.Load() {
					refusedProbe.Store(true)
					w.WriteHeader(http.StatusServiceUnavailable)
				}
			})
		}
		var posts atomic.Int32
		mux.HandleFunc("POST /{$}", func(w http.ResponseWriter, r *http.Request) {
			posts.Add(1)
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBytes))
			var req struct {
				ID, Method string
				Context    telemetry.Meta
			}
			if err != nil || json.Unmarshal(body, &req) != nil || req.ID == "" || req.Method != pricingMethod {
				t.Errorf("invalid RPC on %s: %s (%v)", node, body, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if _, duplicate := requests.LoadOrStore(req.ID, node+":"+req.Context.RequestID); duplicate {
				t.Errorf("duplicate JSON-RPC id %q", req.ID)
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			response := &drainResponse{ResponseWriter: w}
			srv.ServeHTTP(response, r)
			if req.Context.RequestID == "php-A-drain" {
				if response.status != http.StatusServiceUnavailable || w.Header().Get("Cache-Control") != "no-store" {
					t.Errorf("expected 503 no-store, got %d %v", response.status, w.Header())
				}
				t.Logf("php-A-drain: HTTP %d %s, business calls=%d", response.status, w.Header().Get("Cache-Control"), calls.Load())
			}
		})
		host := httptest.NewServer(mux)
		t.Cleanup(func() {
			host.Close()
			want := int32(2)
			if node == "A" {
				want++
			}
			if posts.Load() != want || calls.Load() != 2 {
				t.Errorf("Go %s posts=%d calls=%d", node, posts.Load(), calls.Load())
			}
		})
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		v := discovery.Instance{ID: f.key("go-" + node), Service: pricingService, Node: discovery.Node{URL: host.URL}}
		reg, err := discovery.RegisterGroup(ctx, registry, []discovery.Instance{v})
		f.check(err)
		t.Cleanup(func() { f.check(reg.Close()) })
		return host.Listener.Addr().(*net.TCPAddr).Port, func() {
			cancel()
			select {
			case <-reg.Done():
				f.check(reg.Close())
			case <-time.After(5 * time.Second):
				t.Fatal("registration did not stop")
			}
		}
	}
	resolve := func(port int) {
		t.Helper()
		nodes, err := f.registry.Resolve(t.Context(), pricingService)
		f.check(err)
		var want []discovery.Node
		if port != 0 {
			want = []discovery.Node{{URL: fmt.Sprintf("http://127.0.0.1:%d", port), Weight: 1}}
		}
		if !slices.Equal(nodes, want) {
			t.Fatalf("Go resolved %v, want %v", nodes, want)
		}
	}
	a, stop := start("A")
	f.await("go-A", a, "http", "passing")
	resolve(a)

	// One PHP ServiceClient, one load balancer. Keep the process alive
	// while Hyperf's own refresh loop observes A, then no nodes, then B.
	ctx, cancel := context.WithTimeout(t.Context(), 32*time.Second)
	defer cancel()
	cmd := f.command(ctx, "client", "A")
	var log bytes.Buffer
	cmd.Stderr = &log
	out, err := cmd.StdoutPipe()
	f.check(err)
	f.check(cmd.Start())
	lines := bufio.NewScanner(out)
	defer func() {
		if t.Failed() {
			cancel()
		}
		for lines.Scan() {
			t.Errorf("extra PHP client output %q", lines.Text())
		}
		if err := cmd.Wait(); err != nil || lines.Err() != nil || log.Len() > 0 {
			t.Errorf("PHP client: %v scan=%v stderr=%s", err, lines.Err(), log.String())
		}
	}()
	client := func(node string, port int, traces ...string) {
		var report struct {
			phpReport
			DrainError string
			DrainCode  *int
		}
		if !lines.Scan() || json.Unmarshal(lines.Bytes(), &report) != nil || report.Port != port || report.Node != node {
			t.Fatalf("PHP client %s: %s", node, lines.Text())
		}
		if len(report.IDs) != len(traces) {
			t.Fatalf("invalid RPC IDs: %v", report.IDs)
		}
		for i, id := range report.IDs {
			if got, _ := requests.Load(id); got != node+":"+traces[i] {
				t.Fatalf("RPC %q arrived at %v, want %s:%s", id, got, node, traces[i])
			}
		}
		if node == "A" {
			if report.DrainError != `Hyperf\RpcClient\Exception\RequestException` || report.DrainCode == nil || *report.DrainCode != 0 {
				t.Fatalf("unexpected PHP drain report: %s", lines.Text())
			}
			t.Logf("php-A-drain: PHP %s code=%d", report.DrainError, *report.DrainCode)
		}
		t.Logf("PHP client %+v", report.phpReport)
	}
	client("A", a, "php-A-1", "php-A-2", "php-A-drain")
	// Delay the readiness change until PHP has exercised the stale address.
	// Keep both the registration and the listener alive through its refresh.
	unready.Store(true)
	f.await("go-A", a, "http", "critical")
	if !refusedProbe.Load() {
		t.Fatal("A became critical without a failed readiness probe")
	}
	resolve(0)
	client("empty", 0)
	f.await("go-A", a, "http", "critical")
	t.Log("A still registered: GET /readyz 503, Go and PHP discovered no healthy nodes")
	stop()
	f.awaitControls()
	b, _ := start("B")
	f.await("go-B", b, "tcp", "passing")
	resolve(b)
	client("B", b, "php-B-1", "php-B-2")

	// The second key is occupied. Roll back the first registration without
	// disturbing the independently owned B or the two control registrations.
	first := discovery.Instance{ID: f.key("go-transient"), Service: pricingService, Node: discovery.Node{URL: fmt.Sprintf("http://127.0.0.1:%d", b)}}
	occupied := first
	occupied.ID = f.key("go-B")
	reg, err := discovery.RegisterGroup(t.Context(), f.registry, []discovery.Instance{first, occupied})
	if reg != nil {
		reg.Close()
		t.Fatal("accepted occupied registration key")
	}
	if err == nil || !strings.Contains(err.Error(), "registration key in use") {
		t.Fatalf("unexpected registration error: %v", err)
	}
	f.await("go-B", b, "tcp", "passing")
}

func TestHyperfConsulServer(t *testing.T) {
	f := newConsulFixture(t)
	pool := discovery.New()
	client := Client{Timeout: 3 * time.Second, Transport: f.agent.Transport}
	ctx := t.Context()
	// No stale allowance in this consumer. The pool retains the last good
	// snapshot on lookup errors, so callers must gate sends on Refresh.
	invoke := func(reg discovery.Resolver, id, order string) (Reply, error) {
		if err := pool.Refresh(ctx, reg, pricingService); err != nil {
			return Reply{}, err
		}
		req := telemetry.With(ctx, telemetry.Meta{RequestID: id})
		return client.CallWithPool(req, Call{Method: pricingMethod, Params: pricingQuote{order, pricingAmount}}, pool, nil)
	}
	call := func(node string, port int) {
		f.await("php-"+node, port, "http", "passing")
		reply, err := invoke(f.registry, "go-"+node+"-1", pricingOrder)
		var got pricingResult
		if err != nil || pool.Len() != 1 || json.Unmarshal(reply.Result, &got) != nil || got != (pricingResult{pricingOrder, pricingAmount, node}) {
			t.Fatalf("quote: %+v %v", reply, err)
		}
		_, err = invoke(f.registry, "go-"+node+"-2", "404")
		var remote *Error
		if !errors.As(err, &remote) || remote.Code != -32000 || remote.Message != "Order missing" {
			t.Fatalf("business error: %v", err)
		}
		t.Logf("Go client: %+v error=%v", got, remote)
	}
	a, withdraw := f.server("A")
	call("A", a)
	offline := errors.New("registry offline")
	transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, offline }}
	unavailable, err := discovery.NewConsul(discovery.Config{Endpoint: f.origin, Client: &http.Client{Transport: transport}})
	f.check(err)
	if _, err := invoke(unavailable, "go-offline", pricingOrder); !errors.Is(err, offline) || pool.Len() != 1 {
		t.Fatalf("failed discovery: %v nodes=%d", err, pool.Len())
	}
	t.Log("injected Consul dial failure: retained A, stale budget zero, no send")
	withdraw()
	f.awaitControls()
	if _, err := invoke(f.registry, "go-empty", pricingOrder); !errors.Is(err, discovery.ErrNoNodes) || pool.Len() != 0 {
		t.Fatalf("valid empty discovery: %v nodes=%d", err, pool.Len())
	}
	b, _ := f.server("B")
	call("B", b)
}
