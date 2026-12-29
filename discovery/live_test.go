package discovery

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func env(t *testing.T, key string) string {
	t.Helper()
	endpoint := os.Getenv(key)
	if endpoint == "" {
		t.Skip("requires disposable registry")
	}
	u, e := parseEndpoint(endpoint)
	if e != nil || u.Hostname() != "127.0.0.1" {
		t.Fatal("live tests require loopback")
	}
	return endpoint
}
func require(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func eventually(t *testing.T, ctx context.Context, r Resolver, want ...Node) {
	t.Helper()
	for {
		nodes, err := r.Resolve(ctx, "checkout")
		require(t, err)
		if len(want) == 0 && len(nodes) == 0 {
			return
		}
		if len(want) == 1 && len(nodes) == 1 && want[0] == nodes[0] {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("got %+v, want %+v", nodes, want)
		case <-time.After(125 * time.Millisecond):
		}
	}
}
func TestLiveConsul(t *testing.T) {
	r, err := NewConsul(Config{Endpoint: env(t, "M5_DISCOVERY_CONSUL")})
	require(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	v := Instance{"checkout", "checkout-primary", Node{srv.URL + "/rpc", 3}}
	_, err = r.GetKV(ctx, "hf-m5/order")
	if !errors.Is(err, ErrMissing) {
		t.Fatal("expected missing key", err)
	}
	require(t, r.PutKV(ctx, "hf-m5/order", []byte("audit")))
	raw, err := r.GetKV(ctx, "hf-m5/order")
	require(t, err)
	if string(raw) != "audit" {
		t.Fatal("KV mismatch")
	}
	require(t, r.Register(ctx, v))
	eventually(t, ctx, r, v.Node)
	srv.Close()
	eventually(t, ctx, r)
	require(t, r.Deregister(ctx, v))
	raw, err = r.request(ctx, "GET", "/v1/agent/services", nil, nil)
	require(t, err)
	if strings.Contains(string(raw), v.ID) {
		t.Fatal("service still registered")
	}
	t.Log("Consul KV round trip, TCP check passing -> critical, deregistered")
}

func TestLiveNacos(t *testing.T) {
	r, err := NewNacos(Config{Endpoint: env(t, "M5_DISCOVERY_NACOS"), Group: "HF_TEST"})
	require(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	v := Instance{"checkout", "checkout-primary", Node{srv.URL + "/rpc", 3}}
	require(t, r.Register(ctx, v))
	eventually(t, ctx, r, Node{v.Node.URL, 300})
	require(t, r.Heartbeat(ctx, v))
	if home := os.Getenv("M5_DISCOVERY_PHP"); home != "" {
		u, err := parseEndpoint(v.Node.URL)
		require(t, err)
		cmd := exec.CommandContext(ctx, filepath.Join(home, "bin/php"), "../.github/checks/services/discovery-wire.php", u.Port())
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("PHP observation: %v: %s", err, out)
		}
		t.Log(strings.TrimSpace(string(out)))
	}
	other, err := NewNacos(Config{Endpoint: r.config.Endpoint, Group: "HF_TEST", Protocol: "grpc"})
	require(t, err)
	eventually(t, ctx, other)
	require(t, r.Deregister(ctx, v))
	eventually(t, ctx, r)
	t.Log("Nacos register, healthy weight 300, heartbeat, protocol isolation, empty after deregister")
}
