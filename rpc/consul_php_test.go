package rpc

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/telemetry"
)

const (
	consulService = "PricingService"
	consulMethod  = "/pricing/quote"
	consulOrder   = "18446744073709551615"
	consulAmount  = "1234567890123456.7890"
)

type consulQuote struct {
	ID     string `json:"id"`
	Amount string `json:"amount"`
}

type consulResult struct {
	ID     string `json:"id"`
	Amount string `json:"amount"`
	Node   string `json:"node"`
}

type consulFixture struct {
	t                   *testing.T
	origin, php, suffix string
	agent               *http.Client
	registry            *discovery.Consul
	badPort             int
}

func (f *consulFixture) key(id string) string { return id + "-" + f.suffix }

func (f *consulFixture) check(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *consulFixture) get(path string, dst any) {
	f.t.Helper()
	res, err := f.agent.Get(f.origin + path)
	f.check(err)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		f.t.Fatalf("%s: %s", path, res.Status)
	}
	f.check(json.NewDecoder(res.Body).Decode(dst))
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
		if entry.Service == consulService {
			f.t.Fatalf("unexpected registration %s", id)
		}
	}
}

// Observe Consul independently before either consumer tries discovery.
func (f *consulFixture) await(id string, port int) {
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
		kind := "tcp"
		if strings.HasPrefix(id, "php-") {
			kind = "http"
		}
		want[id] = record{port, "jsonrpc-http", kind, "passing"}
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
		f.get("/v1/health/service/"+consulService, &entries)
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
			f.t.Logf("Consul %s: %+v", consulService, got)
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("Consul got %+v want %+v", got, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (f *consulFixture) command(ctx context.Context, role, node string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, f.php, "-d", "swoole.use_shortname=Off", "testdata/consul.php", role, f.origin, consulService, node)
	cmd.WaitDelay = time.Second
	return cmd
}

type phpReport struct {
	Node string
	IDs  []string
	Port int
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
	var log bytes.Buffer
	cmd.Stderr = &log
	in, err := cmd.StdinPipe()
	f.check(err)
	out, err := cmd.StdoutPipe()
	f.check(err)
	f.check(cmd.Start())
	lines := bufio.NewScanner(out)
	var ready phpReport
	t.Cleanup(func() {
		_, _ = in.Write([]byte("quit\n"))
		in.Close()
		var report phpReport
		ok := lines.Scan() && json.Unmarshal(lines.Bytes(), &report) == nil
		var extra []string
		for lines.Scan() {
			extra = append(extra, lines.Text())
		}
		err := cmd.Wait()
		var ids []string
		if node != "bad" {
			ids = []string{"go-" + node + "-1", "go-" + node + "-2"}
		}
		if err != nil || lines.Err() != nil || !ok || len(extra) > 0 || log.Len() > 0 || report.Node != node || report.Port != ready.Port || !slices.Equal(report.IDs, ids) {
			t.Errorf("PHP %s: exit=%v scan=%v report=%+v extra=%v stderr=%s", node, err, lines.Err(), report, extra, log.String())
		} else {
			t.Logf("PHP received %+v", report)
		}
	})
	// Deregister even if PHP exits after registration but before signalling readiness.
	withdraw := sync.OnceFunc(func() { f.withdraw(id, ready.Port) })
	t.Cleanup(withdraw)
	if !lines.Scan() || json.Unmarshal(lines.Bytes(), &ready) != nil || ready.Port <= 0 || ready.Port > 65535 {
		t.Fatalf("PHP %s did not start: %q", node, lines.Text())
	}
	return ready.Port, withdraw
}

func (f *consulFixture) withdraw(id string, port int) {
	var s struct {
		ID, Service, Address string
		Port                 int
		Meta                 map[string]string
	}
	f.get("/v1/agent/service/"+id, &s)
	if s.ID != id || s.Service != consulService || s.Address != "127.0.0.1" || s.Meta["Protocol"] != "jsonrpc-http" || (port != 0 && s.Port != port) {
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
	if os.Getenv("HF_CONSUL_INTEROP") != "1" {
		t.Skip("requires disposable Consul and Hyperf runtime")
	}
	origin, home := os.Getenv("M5_DISCOVERY_CONSUL"), os.Getenv("HYPERF_PHP_HOME")
	if !regexp.MustCompile(`^http://127\.0\.0\.1:[1-9][0-9]{0,4}$`).MatchString(origin) || !filepath.IsAbs(home) {
		t.Fatal("expected loopback Consul and an absolute HYPERF_PHP_HOME")
	}
	agent := &http.Client{Timeout: 3 * time.Second, Transport: new(http.Transport), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(agent.CloseIdleConnections)
	r, err := discovery.NewConsul(discovery.Config{Endpoint: origin})
	f := &consulFixture{t: t, suffix: rand.Text(), origin: origin, php: filepath.Join(home, "bin", "php"), registry: r, agent: agent}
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
	tcp := discovery.Instance{Service: consulService, ID: f.key("go-tcp"), Node: discovery.Node{URL: url}}
	reg, err := discovery.RegisterGroup(t.Context(), other, []discovery.Instance{tcp})
	f.check(err)
	t.Cleanup(func() { f.check(reg.Close()) })
	f.await("", 0)
	return f
}

func TestHyperfConsulClient(t *testing.T) {
	f := newConsulFixture(t)
	start := func(node string) (int, func()) {
		srv, err := NewServer(3*time.Second, nil)
		f.check(err)
		var calls atomic.Int32
		f.check(Register(srv, consulMethod, func(ctx context.Context, p consulQuote) (consulResult, error) {
			n := calls.Add(1)
			id := telemetry.Current(ctx).RequestID
			wantID := consulOrder
			if n == 2 {
				wantID = "404"
			}
			if n > 2 || id != fmt.Sprintf("php-%s-%d", node, n) || p != (consulQuote{wantID, consulAmount}) {
				t.Errorf("Go %s call %d: %s %+v", node, n, id, p)
			}
			t.Logf("Go %s received request=%s %+v", node, id, p)
			if p.ID == "404" {
				return consulResult{}, &Error{Code: 404, Message: "Order missing"}
			}
			return consulResult{p.ID, p.Amount, node}, nil
		}))
		mux := http.NewServeMux()
		mux.Handle("POST /{$}", srv)
		host := httptest.NewServer(mux)
		t.Cleanup(func() {
			host.Close()
			if calls.Load() != 2 {
				t.Errorf("Go %s calls=%d", node, calls.Load())
			}
		})
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		v := discovery.Instance{ID: f.key("go-" + node), Service: consulService, Node: discovery.Node{URL: host.URL}}
		reg, err := discovery.RegisterGroup(ctx, f.registry, []discovery.Instance{v})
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
	a, stop := start("A")
	f.await("go-A", a)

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
	client := func(node string, port int) {
		var report phpReport
		if !lines.Scan() || json.Unmarshal(lines.Bytes(), &report) != nil || report.Port != port || report.Node != node {
			t.Fatalf("PHP client %s: %s", node, lines.Text())
		}
		if port != 0 && (len(report.IDs) != 2 || report.IDs[0] == "" || report.IDs[1] == "" || report.IDs[0] == report.IDs[1]) {
			t.Fatalf("invalid RPC IDs: %v", report.IDs)
		}
		t.Logf("PHP client %+v", report)
	}
	client("A", a)
	stop()
	f.await("", 0)
	client("empty", 0)
	b, _ := start("B")
	f.await("go-B", b)
	client("B", b)

	// The second key is occupied. Roll back the first registration without
	// disturbing the independently owned B or the two control registrations.
	first := discovery.Instance{ID: f.key("go-transient"), Service: consulService, Node: discovery.Node{URL: fmt.Sprintf("http://127.0.0.1:%d", b)}}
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
	f.await("go-B", b)
}

func TestHyperfConsulServer(t *testing.T) {
	f := newConsulFixture(t)
	pool := discovery.New()
	client := Client{Timeout: 3 * time.Second, Transport: f.agent.Transport}
	ctx := t.Context()
	// No stale allowance in this consumer. The pool retains the last good
	// snapshot on lookup errors, so callers must gate sends on Refresh.
	invoke := func(reg discovery.Resolver, id, order string) (Reply, error) {
		if err := pool.Refresh(ctx, reg, consulService); err != nil {
			return Reply{}, err
		}
		req := telemetry.With(ctx, telemetry.Meta{RequestID: id})
		return client.CallWithPool(req, Call{Method: consulMethod, Params: consulQuote{order, consulAmount}}, pool, nil)
	}
	call := func(node string, port int) {
		f.await("php-"+node, port)
		reply, err := invoke(f.registry, "go-"+node+"-1", consulOrder)
		var got consulResult
		if err != nil || pool.Len() != 1 || json.Unmarshal(reply.Result, &got) != nil || got != (consulResult{consulOrder, consulAmount, node}) {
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
	if _, err := invoke(unavailable, "go-offline", consulOrder); !errors.Is(err, offline) || pool.Len() != 1 {
		t.Fatalf("failed discovery: %v nodes=%d", err, pool.Len())
	}
	t.Log("injected Consul dial failure: retained A, stale budget zero, no send")
	withdraw()
	f.await("", 0)
	if _, err := invoke(f.registry, "go-empty", consulOrder); !errors.Is(err, discovery.ErrNoNodes) || pool.Len() != 0 {
		t.Fatalf("valid empty discovery: %v nodes=%d", err, pool.Len())
	}
	b, _ := f.server("B")
	call("B", b)
}
