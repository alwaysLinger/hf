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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/governance"
	"github.com/hyperf/hf/telemetry"
)

func TestHyperfTyped(t *testing.T) {
	testHyperfTyped(t, 0, false)
}

func TestHyperfTypedPool(t *testing.T) {
	t.Run("eject on first failure", func(t *testing.T) { testHyperfTyped(t, 1, false) })
	t.Run("prefer another node before ejection", func(t *testing.T) { testHyperfTyped(t, 2, false) })
	t.Run("prefer untried nodes before ejection", func(t *testing.T) { testHyperfTyped(t, 2, true) })
}

// A zero threshold exercises the direct client without a pool.
func testHyperfTyped(t *testing.T, threshold int, preferUntried bool) {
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
	var calls atomic.Int32
	quote := func(ctx context.Context, p price) (price, error) {
		calls.Add(1)
		if p.ID == "404" {
			return price{}, &Error{Code: 404, Message: "Order missing", Data: json.RawMessage(reason)}
		}
		return p, nil
	}
	var mu sync.Mutex
	var rejected string
	provider := func(name string) (*Server, string) {
		t.Helper()
		server, err := NewServer(4*time.Second, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := Register(server, method, quote); err != nil {
			t.Fatal(err)
		}
		mux := http.NewServeMux()
		mux.HandleFunc("POST /rpc", func(w http.ResponseWriter, r *http.Request) {
			response := &drainResponse{ResponseWriter: w}
			server.ServeHTTP(response, r)
			if response.status == http.StatusServiceUnavailable {
				mu.Lock()
				rejected += name
				mu.Unlock()
			}
		})
		host := httptest.NewServer(mux)
		t.Cleanup(host.Close)
		return server, host.URL + "/rpc"
	}
	checkRejected := func(want string) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if rejected != want || calls.Load() != 3 {
			t.Fatalf("Go 503s in order %q, want %q, business calls %d, want 3", rejected, want, calls.Load())
		}
		rejected = ""
	}
	server, first := provider("A")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	php := exec.CommandContext(ctx, filepath.Join(home, "bin", "php"), "-d", "swoole.use_shortname=Off", "testdata/typed.php", first)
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
	var beforeQuote, before404 string
	if threshold > 0 {
		// All Go providers now reject new calls without entering the
		// handler. All three typed replies must come from PHP.
		server.BeginHTTPDrain()
		pool, err = discovery.NewResilient(threshold, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		nodes := []discovery.Node{{URL: first, Weight: 5}, {URL: endpoint, Weight: 1}}
		beforeQuote = "A"
		if preferUntried {
			other, second := provider("B")
			other.BeginHTTPDrain()
			// Keep A and B ahead of C for the first two logical calls.
			nodes = []discovery.Node{{URL: first, Weight: 9}, {URL: second, Weight: 2}, {URL: endpoint, Weight: 1}}
			pool.SetPreferUntriedNodesOnRetry(true)
			beforeQuote, before404 = "AB", "AB"
		} else if threshold == 2 {
			pool.SetPreferDifferentNodeOnRetry(true)
			before404 = "A"
		}
		if err := pool.Replace(nodes); err != nil {
			t.Fatal(err)
		}
		client.Next = nil
		client.Policy = governance.Policy{Attempts: len(nodes)}
		invoke = func(id string) (price, error) {
			return InvokeWithPool[price, price](ctx, client, method, price{id, sample.Amount}, true, pool, nil)
		}
	}
	if got, err := invoke(sample.ID); err != nil || got != sample {
		t.Fatalf("quoted amount: %+v %v", got, err)
	}
	checkRejected(beforeQuote)
	var failure *Error
	if got, err := invoke("404"); got != (price{}) || !errors.As(err, &failure) || failure.Code != 404 || failure.Message != "Order missing" || string(failure.Data) != reason {
		t.Fatalf("business error: %+v %v", got, err)
	}
	checkRejected(before404)
	if got, err := invoke("malformed"); got != (price{}) || !errors.Is(err, ErrProtocol) {
		t.Fatalf("mistyped reply: %+v %v", got, err)
	}
	checkRejected("")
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
		if preferUntried {
			t.Log("9:2:1, threshold 2: A 503 -> B 503 -> PHP quote, A 503 -> B 503 -> PHP 404, PHP malformed result, no new Go business calls")
		} else {
			t.Log("5:1, threshold 2: A 503 -> PHP quote, A 503 -> PHP 404, PHP malformed result, no new Go business calls")
		}
	}
	if scanner.Scan() || scanner.Err() != nil {
		t.Fatalf("unexpected PHP output: %s %v", scanner.Text(), scanner.Err())
	}
	t.Log("Go -> Hyperf PHP: exact ID and amount, trace and deadline, business error and malformed result rejected")
}
