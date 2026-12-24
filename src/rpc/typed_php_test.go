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

	"github.com/huangdijia/hyperf-go/src/telemetry"
)

func TestHyperfTyped(t *testing.T) {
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
	mux := http.NewServeMux()
	mux.Handle("POST /rpc", server)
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
	if got, err := invoke(sample.ID); err != nil || got != sample {
		t.Fatalf("quoted amount: %+v %v", got, err)
	}
	var failure *Error
	if got, err := invoke("404"); got != (price{}) || !errors.As(err, &failure) || failure.Code != 404 || failure.Message != "Order missing" || string(failure.Data) != reason {
		t.Fatalf("business error: %+v %v", got, err)
	}
	if got, err := invoke("malformed"); got != (price{}) || !errors.Is(err, ErrProtocol) {
		t.Fatalf("mistyped reply: %+v %v", got, err)
	}
	if scanner.Scan() || scanner.Err() != nil {
		t.Fatalf("unexpected PHP output: %s %v", scanner.Text(), scanner.Err())
	}
	t.Log("Go -> Hyperf PHP: exact ID and amount, trace and deadline, business error and malformed result rejected")
}
