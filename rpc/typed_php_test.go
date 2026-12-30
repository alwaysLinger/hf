package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/governance"
	"github.com/hyperf/hf/telemetry"
)

func TestHyperfTyped(t *testing.T) {
	testHyperfTyped(t, 0)
}

func TestHyperfTypedPool(t *testing.T) {
	t.Run("eject on first failure", func(t *testing.T) { testHyperfTyped(t, 1) })
	t.Run("prefer another node before ejection", func(t *testing.T) { testHyperfTyped(t, 2) })
}

// A zero threshold exercises the direct client without a pool.
func testHyperfTyped(t *testing.T, threshold int) {
	t.Helper()
	if os.Getenv("M13_PHP") != "1" {
		t.Skip("requires isolated Hyperf runtime")
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("HYPERF_PHP_HOME must be absolute")
	}
	type price struct {
		ID     string `json:"id"`
		Amount string `json:"amount"`
	}
	const method = "/pricing/quote"
	const reason = `{"reason":"absent"}`
	sample := price{"18446744073709551615", "1234567890123456.7890"}
	server, err := NewServer(4*time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	err = Register(server, method, func(ctx context.Context, p price) (price, error) {
		calls.Add(1)
		if p.ID == "404" {
			return price{}, &Error{Code: 404, Message: "Order missing", Data: json.RawMessage(reason)}
		}
		return p, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var rejected atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /rpc", func(w http.ResponseWriter, r *http.Request) {
		response := &drainResponse{ResponseWriter: w}
		server.ServeHTTP(response, r)
		if response.status == http.StatusServiceUnavailable {
			rejected.Add(1)
		}
	})
	host := httptest.NewServer(mux)
	defer host.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	php := exec.CommandContext(ctx, filepath.Join(home, "bin", "php"), "-d", "swoole.use_shortname=Off", "testdata/typed.php", host.URL+"/rpc")
	var log bytes.Buffer
	php.Stderr = &log
	stdout, err := php.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = php.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if t.Failed() {
			cancel()
		}
		if err := php.Wait(); err != nil || log.Len() != 0 {
			t.Errorf("PHP: %v %s", err, log.String())
		}
	}()
	// The PHP process publishes its random port only after checking all
	// four responses. Invalid params must never enter the business handler.
	scanner := bufio.NewScanner(stdout)
	if !scanner.Scan() {
		t.Fatalf("no PHP listener: %v", scanner.Err())
	}
	port, err := strconv.ParseUint(scanner.Text(), 10, 16)
	if err != nil || port == 0 || calls.Load() != 3 {
		t.Fatalf("listener %q, calls %d", scanner.Text(), calls.Load())
	}
	t.Log("Hyperf PHP -> Go: named and positional, integer and string IDs, invalid params and business error")
	endpoint := "http://127.0.0.1:" + scanner.Text() + "/rpc"
	transport := new(http.Transport)
	defer transport.CloseIdleConnections()
	client := &Client{Next: func() (string, error) { return endpoint, nil }, Timeout: 4 * time.Second, Transport: transport}
	ctx = telemetry.With(ctx, telemetry.Meta{RequestID: "go-typed"})
	invoke := func(id string) (price, error) {
		return Invoke[price, price](ctx, client, method, price{id, sample.Amount}, true)
	}
	var pool *discovery.Pool
	if threshold > 0 {
		// Reuse the Go provider as A. It now rejects new calls without
		// entering the handler. All three typed replies must come from PHP B.
		server.BeginHTTPDrain()
		pool, err = discovery.NewResilient(threshold, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if threshold == 2 {
			pool.SetPreferDifferentNodeOnRetry(true)
		}
		if err := pool.Replace([]discovery.Node{{URL: host.URL + "/rpc", Weight: 5}, {URL: endpoint, Weight: 1}}); err != nil {
			t.Fatal(err)
		}
		client.Next = nil
		client.Policy = governance.Policy{Attempts: 2}
		invoke = func(id string) (price, error) {
			return InvokeWithPool[price, price](ctx, client, method, price{id, sample.Amount}, true, pool, nil)
		}
	}
	if got, err := invoke(sample.ID); err != nil || got != sample {
		t.Fatalf("quoted amount: %+v %v", got, err)
	}
	if pool != nil && rejected.Load() != 1 {
		t.Fatalf("expected one 503 before the PHP quote, got %d", rejected.Load())
	}
	var failure *Error
	if got, err := invoke("404"); got != (price{}) || !errors.As(err, &failure) || failure.Code != 404 || failure.Message != "Order missing" || string(failure.Data) != reason {
		t.Fatalf("business error: %+v %v", got, err)
	}
	if rejected.Load() != int32(threshold) {
		t.Fatalf("expected %d rejections before the PHP business error, got %d", threshold, rejected.Load())
	}
	if got, err := invoke("malformed"); got != (price{}) || !errors.Is(err, ErrProtocol) {
		t.Fatalf("mistyped reply: %+v %v", got, err)
	}
	if calls.Load() != 3 || rejected.Load() != int32(threshold) {
		t.Fatalf("unexpected Go traffic: business calls=%d, rejections=%d", calls.Load(), rejected.Load())
	}
	switch threshold {
	case 1:
		if _, err := pool.Next(); err != discovery.ErrNoNodes {
			t.Fatal("expected both failing nodes ejected", err)
		}
		t.Log("one local 503, then PHP success and business error before malformed result ejects PHP endpoint")
	case 2:
		if node, err := pool.Next(); err != nil || node.URL != endpoint {
			t.Fatal("expected PHP endpoint to remain eligible after one malformed result", node, err)
		}
		t.Log("5:1, threshold 2: A 503 -> PHP quote, A 503 -> PHP 404, PHP malformed result, no new Go business calls")
	}
	if scanner.Scan() || scanner.Err() != nil {
		t.Fatalf("unexpected PHP output: %s %v", scanner.Text(), scanner.Err())
	}
	t.Log("Go -> Hyperf PHP: exact ID and amount, trace and deadline, business error and malformed result rejected")
}
