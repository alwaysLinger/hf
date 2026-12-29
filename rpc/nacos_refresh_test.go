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
	"sync"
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
	// Drain any forwarded list requests before withdrawing A. Neither
	// watcher may read the empty list until the fault is lifted.
	var gate sync.RWMutex
	var offline bool
	setOffline := func(v bool) {
		gate.Lock()
		offline = v
		gate.Unlock()
	}
	var phpErrors, goErrors atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != "/nacos/v1/ns/instance/list" || q.Get("serviceName") != pricingService || q.Get("groupName") != f.group || q.Get("namespaceId") != f.namespace {
			t.Errorf("unexpected discovery request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gate.RLock()
		defer gate.RUnlock()
		if !offline {
			forward.ServeHTTP(w, r)
			return
		}
		http.Error(w, "discovery offline", http.StatusServiceUnavailable)
		// HF sends healthyOnly=true. Count only the PHP refreshes.
		if q.Get("healthyOnly") != "true" {
			phpErrors.Add(1)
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
	pool := discovery.New()
	resolver := lookup.driver(nil)
	done := make(chan error, 1)
	go func() {
		done <- resolver.Watch(ctx, pricingService, pool, 250*time.Millisecond, func(err error) {
			if !errors.Is(err, discovery.ErrResponse) || !strings.Contains(err.Error(), "503") {
				t.Errorf("unexpected watch error: %v", err)
				return
			}
			goErrors.Add(1)
		})
	}()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("watch: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("watch did not stop")
		}
	}()
	await := func(phase string, ready func() bool) {
		t.Helper()
		timeout := time.After(17 * time.Second)
		for !ready() {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-timeout:
				t.Fatalf("%s: nodes=%d Go 503s=%d PHP 503s=%d", phase, pool.Len(), goErrors.Load(), phpErrors.Load())
			case <-time.After(25 * time.Millisecond):
			}
		}
	}
	client := &Client{Transport: f.agent.Transport, Timeout: 3 * time.Second}
	call := func(phase string, size int, want error) {
		t.Helper()
		await(phase, func() bool { return pool.Len() == size })
		c := telemetry.With(ctx, telemetry.Meta{RequestID: "go-" + phase})
		got, err := InvokeWithPool[pricingQuote, pricingResult](c, client, pricingMethod, pricingQuote{pricingOrder, pricingAmount}, true, pool, nil)
		if !errors.Is(err, want) || pool.Len() != size || want == nil && got != (pricingResult{pricingOrder, pricingAmount, phase}) {
			t.Fatalf("Go %s: %+v %v, nodes=%d", phase, got, err, pool.Len())
		}
		if err != nil {
			t.Logf("go-%s: %v, retained %d nodes", phase, err, pool.Len())
		}
	}
	call("A", 1, nil)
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
		t.Logf("%s PHP port=%d PHP refresh errors=%d Go 503s=%d received=%v", phase, port, phpErrors.Load(), goErrors.Load(), got)
	}

	observe("A", a, "A:go-A", "A:php-A")
	setOffline(true)
	withdraw()
	f.await(nil, "", 0)
	await("stale", func() bool { return goErrors.Load() >= 2 && phpErrors.Load() >= 2 })
	node, err := pool.Next()
	if err != nil || pool.Len() != 1 || node.URL != fmt.Sprintf("http://127.0.0.1:%d", a) {
		t.Fatalf("failed refresh retained %+v %v", node, err)
	}
	// Two PHP polling cycles have elapsed since Go accepted A. Enabling
	// the limit now must not give that same address another second.
	f.check(pool.SetMaxSnapshotAge(time.Second))
	call("expired", 1, discovery.ErrStaleSnapshot)
	_, err = in.Write([]byte("stale\n"))
	f.check(err)
	observe("stale", a, "A:php-stale")

	setOffline(false)
	call("empty", 0, discovery.ErrNoNodes)
	observe("empty", 0)
	b, _ := receipts.provider(f, "B", 1, nil)
	f.await(map[string]providerState{f.key("B"): {b, 1, true}}, "", 0)
	call("B", 1, nil)
	observe("B", b, "B:go-B", "B:php-B")
}
