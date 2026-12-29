package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/telemetry"
)

// Only discovery goes through the fault injector. Registration, withdrawal and
// the independent catalog observer keep talking directly to the real server.
func TestHyperfNacosRefresh(t *testing.T) {
	f := newNacosFixture(t)
	target, err := url.Parse(f.origin)
	f.check(err)
	forward := httputil.NewSingleHostReverseProxy(target)
	forward.Transport = f.agent.Transport
	var offline atomic.Bool
	var phpErrors atomic.Int32
	twice := make(chan struct{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != "/nacos/v1/ns/instance/list" || q.Get("serviceName") != pricingService || q.Get("groupName") != f.group || q.Get("namespaceId") != f.namespace {
			t.Errorf("unexpected discovery request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !offline.Load() {
			forward.ServeHTTP(w, r)
			return
		}
		http.Error(w, "discovery offline", http.StatusServiceUnavailable)
		// HF sends healthyOnly=true. Count only the PHP refreshes.
		if q.Get("healthyOnly") != "true" && phpErrors.Add(1) == 2 {
			close(twice)
		}
	}))
	defer proxy.Close()
	endpoint := *f.registryFixture
	endpoint.origin = proxy.URL
	lookup := nacosFixture{&endpoint, f.group, f.namespace}

	var receipts nacosReceipts
	a, withdraw := receipts.provider(f, "A", 1, nil)
	f.await(map[string]providerState{f.key("A"): {a, 1, true}}, "", 0)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	pool := discovery.New()
	resolver := lookup.driver(nil)
	client := &Client{Transport: f.agent.Transport, Timeout: 3 * time.Second}
	call := func(phase string) {
		t.Helper()
		err := pool.Refresh(ctx, resolver, pricingService)
		if phase == "stale" {
			node, e := pool.Next()
			if !errors.Is(err, discovery.ErrResponse) || !strings.Contains(err.Error(), "503") || pool.Len() != 1 || e != nil || node.URL != fmt.Sprintf("http://127.0.0.1:%d", a) {
				t.Fatalf("failed refresh: %v retained %+v %v", err, node, e)
			}
			return // This caller rejects stale routes even though the pool retained A.
		}
		f.check(err)
		c := telemetry.With(ctx, telemetry.Meta{RequestID: "go-" + phase})
		got, err := InvokeWithPool[pricingQuote, pricingResult](c, client, pricingMethod, pricingQuote{pricingOrder, pricingAmount}, true, pool, nil)
		if phase == "empty" {
			if !errors.Is(err, discovery.ErrNoNodes) || pool.Len() != 0 {
				t.Fatalf("empty pool: %v", err)
			}
		} else if err != nil || pool.Len() != 1 || got != (pricingResult{pricingOrder, pricingAmount, phase}) {
			t.Fatalf("Go %s: %+v %v", phase, got, err)
		}
	}
	call("A")
	cmd := lookup.command(ctx, "refresh")
	var log bytes.Buffer
	cmd.Stderr = &log
	in, err := cmd.StdinPipe()
	f.check(err)
	out, err := cmd.StdoutPipe()
	f.check(err)
	f.check(cmd.Start())
	lines := bufio.NewScanner(out)
	defer func() {
		in.Close()
		if t.Failed() {
			cancel()
		}
		for lines.Scan() {
			t.Errorf("extra PHP output: %s", lines.Text())
		}
		if err := cmd.Wait(); err != nil || lines.Err() != nil || log.Len() != 0 {
			t.Errorf("PHP: %v scan=%v stderr=%s", err, lines.Err(), log.String())
		}
		if got := receipts.take(); len(got) != 0 {
			t.Errorf("late requests %v", got)
		}
	}()
	observe := func(phase string, port int, want ...string) {
		t.Helper()
		var report phpReport
		if !lines.Scan() || json.Unmarshal(lines.Bytes(), &report) != nil || report.Node != phase || report.Port != port {
			t.Fatalf("expected PHP %s on %d, got %q", phase, port, lines.Text())
		}
		got := receipts.take()
		// PHP may refresh B before Go has observed the new catalog entry.
		// The two independent callers have no ordering requirement.
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("%s received %v want %v", phase, got, want)
		}
		t.Logf("%s PHP port=%d PHP refresh errors=%d received=%v", phase, port, phpErrors.Load(), got)
	}

	observe("A", a, "A:go-A", "A:php-A")
	offline.Store(true)
	withdraw()
	f.await(nil, "", 0)
	call("stale")
	select {
	case <-twice:
	case <-time.After(17 * time.Second):
		t.Fatalf("PHP refresh errors=%d", phpErrors.Load())
	}
	// Two PHP polling cycles have elapsed since Go accepted A. Enabling
	// the limit now must not give that same address another second.
	f.check(pool.SetMaxSnapshotAge(time.Second))
	expired := telemetry.With(ctx, telemetry.Meta{RequestID: "go-expired"})
	_, err = InvokeWithPool[pricingQuote, pricingResult](expired, client, pricingMethod, pricingQuote{pricingOrder, pricingAmount}, true, pool, nil)
	if !errors.Is(err, discovery.ErrStaleSnapshot) || pool.Len() != 1 {
		t.Fatalf("expired snapshot: %v, retained %d nodes", err, pool.Len())
	}
	t.Logf("go-expired: %v, retained %d nodes", err, pool.Len())
	_, err = in.Write([]byte("stale\n"))
	f.check(err)
	observe("stale", a, "A:php-stale")

	offline.Store(false)
	call("empty")
	observe("empty", 0)
	b, _ := receipts.provider(f, "B", 1, nil)
	f.await(map[string]providerState{f.key("B"): {b, 1, true}}, "", 0)
	call("B")
	observe("B", b, "B:go-B", "B:php-B")
}
