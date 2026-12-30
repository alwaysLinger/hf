package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestM38ConsulRollback(t *testing.T) {
	if os.Getenv("M38_REGISTRY") != "consul" {
		t.Skip("requires the private M38 consul fixture")
	}
	verifyGroupRollback(t, env(t, "M5_DISCOVERY_CONSUL"), true)
}

func TestM38NacosRollback(t *testing.T) {
	if os.Getenv("M38_REGISTRY") != "nacos" {
		t.Skip("requires the private M38 nacos fixture")
	}
	verifyGroupRollback(t, env(t, "M5_DISCOVERY_NACOS"), false)
}

func verifyGroupRollback(t *testing.T, endpoint string, consul bool) {
	t.Run("registrationPolicy", func(t *testing.T) { verifyRegistrationPolicy(t, endpoint, consul) })
	ctx, stop := context.WithTimeout(t.Context(), 30*time.Second)
	defer stop()
	const service = "hf-m38"
	group := make([]Instance, 3)
	for i, id := range []string{"hf-m38-a", "hf-m38-b", "hf-m38-c"} {
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()
		group[i] = Instance{service, id, Node{srv.URL, 1}}
	}
	config := Config{Endpoint: endpoint, Group: "HF_M38"}
	observer, err := build(config)
	require(t, err)
	// Include unhealthy records. A passing-only lookup could hide stale
	// instances. Check disabled Nacos addresses separately below.
	records := func() []int {
		t.Helper()
		var ports []int
		if consul {
			raw, err := observer.request(ctx, "GET", "/v1/agent/services", nil, nil)
			require(t, err)
			var entries map[string]struct {
				Service string
				Port    int
			}
			require(t, json.Unmarshal(raw, &entries))
			if entries == nil {
				t.Fatal("invalid agent services")
			}
			for _, entry := range entries {
				if entry.Service == service {
					ports = append(ports, entry.Port)
				}
			}
		} else {
			q := (&Nacos{observer}).params(service)
			q.Set("healthyOnly", "false")
			raw, err := observer.request(ctx, "GET", prefix+"/list", q, nil)
			require(t, err)
			var entries struct{ Hosts []struct{ Port int } }
			require(t, json.Unmarshal(raw, &entries))
			if entries.Hosts == nil {
				t.Fatal("invalid Nacos host list")
			}
			for _, host := range entries.Hosts {
				ports = append(ports, host.Port)
			}
		}
		slices.Sort(ports)
		return ports
	}
	expect := func(instances ...Instance) {
		t.Helper()
		var want []int
		for _, v := range instances {
			a, err := parseInstance(v)
			require(t, err)
			want = append(want, a.Port)
		}
		slices.Sort(want)
		// Nacos discovery can briefly lag a successful catalog mutation.
		// Bound this well below the ephemeral registration expiry.
		deadline := time.Now().Add(2 * time.Second)
		for {
			got := records()
			if slices.Equal(got, want) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("registered ports=%v want=%v", got, want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	expect()
	start, cancel := context.WithCancel(ctx)
	defer cancel()
	lost := errors.New("registration reply lost")
	var writes, deletes atomic.Int32
	config.Client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		res, err := http.DefaultTransport.RoundTrip(req)
		if err != nil || res.StatusCode != 200 {
			return res, err
		}
		switch {
		case req.URL.Path == "/v1/agent/service/register" || req.Method == "POST" && req.URL.Path == prefix:
			if writes.Add(1) == 2 {
				defer res.Body.Close()
				_, err := io.ReadAll(res.Body)
				require(t, err)
				expect(group[:2]...)
				cancel()
				return nil, lost
			}
		case strings.HasPrefix(req.URL.Path, "/v1/agent/service/deregister/") || req.Method == "DELETE" && req.URL.Path == prefix:
			deletes.Add(1)
		}
		return res, nil
	})}
	var r Registry
	if consul {
		r, err = NewConsul(config)
	} else {
		r, err = NewNacos(config)
	}
	require(t, err)
	reg, err := RegisterGroup(start, r, group)
	if reg != nil || !errors.Is(err, lost) || writes.Load() != 2 {
		t.Fatalf("partial registration: reg=%v err=%v writes=%d", reg, err, writes.Load())
	}
	expect()
	if deletes.Load() != 2 {
		t.Fatal("rollback count", deletes.Load())
	}
	// Retry only after confirming complete withdrawal.
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	reg, err = RegisterGroup(run, r, group)
	require(t, err)
	defer reg.Close()
	expect(group...)
	cancel()
	select {
	case <-reg.Done():
	case <-ctx.Done():
		t.Fatal("withdrawal timeout")
	}
	require(t, reg.Close())
	require(t, reg.Close())
	expect()
	if deletes.Load() != 5 || writes.Load() != 5 {
		t.Fatalf("writes=%d deletes=%d", writes.Load(), deletes.Load())
	}
	t.Log("registration 2 visible before lost reply; canceled rollback 2 -> 0, recovered 3 -> 0, repeated Close withdrew once")

	// The transport forwards all requests from now on. Occupy the second
	// slot with a separate registration, then try to register the whole group.
	other := group[1]
	if !consul {
		other.ID = "external"
	}
	require(t, r.Register(ctx, other))
	expect(other)
	if reg, err := RegisterGroup(ctx, r, group); reg != nil || err == nil {
		if reg != nil {
			reg.Close()
		}
		t.Fatal("accepted occupied key")
	}
	expect(other)
	if writes.Load() != 7 || deletes.Load() != 6 {
		t.Fatalf("occupied key: writes=%d deletes=%d", writes.Load(), deletes.Load())
	}
	require(t, r.Deregister(ctx, other))
	expect()
	t.Log("occupied second key: first member withdrawn, existing registration preserved")

	if !consul {
		n := &Nacos{observer}
		q, err := n.instance(ctx, other)
		require(t, err)
		q.Set("enabled", "false")
		_, err = n.request(ctx, "POST", prefix, q, nil)
		require(t, err)
		if reg, err := RegisterGroup(ctx, r, group); reg != nil || err == nil {
			if reg != nil {
				reg.Close()
			}
			t.Fatal("overwrote disabled address")
		}
		raw, err := n.request(ctx, "GET", prefix, q, nil)
		require(t, err)
		var record struct{ Metadata map[string]string }
		require(t, json.Unmarshal(raw, &record))
		if record.Metadata["id"] != other.ID || writes.Load() != 8 || deletes.Load() != 8 {
			t.Fatalf("disabled address: metadata=%v writes=%d deletes=%d", record.Metadata, writes.Load(), deletes.Load())
		}
		require(t, n.Deregister(ctx, other))
		t.Log("disabled Nacos address with a different ID preserved")
	}
}
