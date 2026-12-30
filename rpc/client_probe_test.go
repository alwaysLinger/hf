package rpc

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/governance"
)

// Start one real request and wait for the server to receive it before
// checking whether another request can pass the circuit concurrently.
func concurrentProbe(t *testing.T, entered <-chan struct{}, release context.CancelFunc, call func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- call() }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal("probe did not reach peer", err)
	}
	other := call()
	release()
	if err := <-done; err != nil {
		t.Fatal("probe failed", err)
	}
	return other
}

func TestHalfOpenRPCProbe(t *testing.T) {
	const cooldown = 150 * time.Millisecond
	for _, tc := range []struct {
		name          string
		window, typed bool
	}{
		{name: "control"},
		{name: "empty"},
		{name: "consecutive"},
		{name: "window", window: true},
		{name: "typed", typed: true},
		{name: "typed-window", window: true, typed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var received atomic.Int32
			entered := make(chan struct{})
			hold, release := context.WithCancel(t.Context())
			handler := fixture(t)
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch received.Add(1) {
				case 1:
					w.WriteHeader(503)
					return
				case 2:
					close(entered)
					<-hold.Done()
				}
				handler.ServeHTTP(w, r)
			}))
			defer peer.Close()
			defer release()
			pool := discovery.New()
			if err := pool.Replace([]discovery.Node{{URL: peer.URL}}); err != nil {
				t.Fatal(err)
			}
			breaker, _ := governance.NewBreaker(1, cooldown)
			if tc.window {
				breaker, _ = governance.NewWindowBreaker(1, time.Minute, cooldown)
			}
			client := Client{Timeout: 10 * time.Second, Policy: governance.Policy{Breaker: breaker}}
			ctx := t.Context()
			call := func(input lookup) error {
				if tc.typed {
					_, err := InvokeWithPool[lookup, lookup](ctx, &client, "/echo", input, false, pool, nil)
					return err
				}
				_, err := client.CallWithPool(ctx, Call{Method: "/echo", Params: input}, pool, nil)
				return err
			}

			probe := func() error { return call(lookup{}) }
			if err := probe(); err != HTTPError(503) {
				t.Fatal(err)
			}
			if err := probe(); err != governance.ErrOpen || received.Load() != 1 {
				t.Fatal("circuit did not open", err, received.Load())
			}
			time.Sleep(cooldown)
			switch tc.name {
			case "control":
			case "empty":
				_, err := client.CallWithPool(ctx, Call{Method: "/echo", Params: lookup{}}, discovery.New(), nil)
				if err != discovery.ErrNoNodes || received.Load() != 1 {
					t.Fatal("empty pool", err, received.Load())
				}
			default:
				err := call(lookup{ID: strings.Repeat("x", MaxBytes)})
				if err == nil || err.Error() != "rpc: oversized or invalid request" || received.Load() != 1 {
					t.Fatal("expected a local rejection", err, received.Load())
				}
				t.Logf("local rejection %v, peer received %d", err, received.Load())
			}
			other := concurrentProbe(t, entered, release, probe)
			if other != governance.ErrOpen || received.Load() != 2 {
				t.Fatalf("concurrent call %v, peer received %d", other, received.Load())
			}
			if err := probe(); err != nil || received.Load() != 3 {
				t.Fatal("probe did not restore service", err, received.Load())
			}
		})
	}
}

func TestHalfOpenRPCOutcome(t *testing.T) {
	const cooldown = 150 * time.Millisecond
	for _, tc := range []struct {
		name   string
		want   error
		reopen bool
	}{
		{"503", HTTPError(503), true},
		{"transport", io.EOF, true},
		{"timeout", context.DeadlineExceeded, true},
		{"cancel", context.Canceled, false},
		{"business", nil, false},
		{"success", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var received atomic.Int32
			entered := make(chan struct{})
			hold, release := context.WithCancel(t.Context())
			handler := fixture(t)
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch received.Add(1) {
				case 1:
					w.WriteHeader(503)
					return
				case 2:
					switch tc.name {
					case "503":
						w.WriteHeader(503)
					case "transport":
						io.Copy(io.Discard, r.Body)
						panic(http.ErrAbortHandler)
					case "timeout":
						io.Copy(io.Discard, r.Body)
						<-r.Context().Done()
					case "cancel":
						cancel()
					case "business", "success":
						handler.ServeHTTP(w, r)
					}
					return
				case 3:
					close(entered)
					<-hold.Done()
				}
				handler.ServeHTTP(w, r)
			}))
			defer peer.Close()
			defer release()
			breaker, _ := governance.NewWindowBreaker(1, time.Minute, cooldown)
			c := Client{Next: func() (string, error) { return peer.URL, nil }, Timeout: 5 * time.Second, Policy: governance.Policy{Breaker: breaker}}
			next := func() error {
				_, err := Invoke[lookup, lookup](t.Context(), &c, "/echo", lookup{}, false)
				return err
			}
			if err := next(); err != HTTPError(503) {
				t.Fatal(err)
			}
			time.Sleep(cooldown)
			if tc.name == "timeout" {
				var stop context.CancelFunc
				ctx, stop = context.WithTimeout(ctx, time.Second)
				defer stop()
			}
			method := "/echo"
			if tc.name == "business" {
				method = "/fail"
			}
			_, err := Invoke[lookup, lookup](ctx, &c, method, lookup{}, false)
			if received.Load() != 2 {
				t.Fatal("missing probe", err, received.Load())
			}
			if tc.name == "business" {
				if remote, ok := errors.AsType[*Error](err); !ok || remote.Code != 404 {
					t.Fatal(err)
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
			if tc.reopen {
				if err := next(); err != governance.ErrOpen || received.Load() != 2 {
					t.Fatal("probe did not reopen circuit", err, received.Load())
				}
				time.Sleep(cooldown)
			}
			// A business response restores normal concurrency. A canceled
			// probe or a new cooldown still requires one successful probe.
			other := concurrentProbe(t, entered, release, next)
			if tc.name == "business" || tc.name == "success" {
				if other != nil || received.Load() != 4 {
					t.Fatal("response did not restore service", other, received.Load())
				}
			} else if other != governance.ErrOpen || received.Load() != 3 {
				t.Fatal("admitted a second probe", other, received.Load())
			}
		})
	}
}

func TestRPCUnsentErrors(t *testing.T) {
	var received atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		w.WriteHeader(503)
	}))
	defer peer.Close()
	selection := errors.New("selection failed")
	for _, tc := range []struct {
		name, endpoint string
		failure        error
	}{
		{"selection", "", selection},
		{"status", "", HTTPError(503)},
		{"parse", "%", nil},
		{"scheme", "ftp://invalid", nil},
		{"expiry", peer.URL, nil},
		{"explicit", "", selection},
		{"neutral", "", selection},
	} {
		t.Run(tc.name, func(t *testing.T) {
			received.Store(0)
			breaker, _ := governance.NewBreaker(2, time.Minute)
			direct := Client{Next: func() (string, error) { return peer.URL, nil }, Timeout: 5 * time.Second, Policy: governance.Policy{Attempts: 2, Breaker: breaker}}
			call := func() error {
				_, err := direct.Call(t.Context(), Call{Method: "/echo", Params: lookup{}})
				return err
			}
			if err := call(); err != HTTPError(503) {
				t.Fatal(err)
			}
			ctx := t.Context()
			if tc.name == "expiry" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}
			var selections int
			local := direct
			local.Next = func() (string, error) {
				selections++
				if tc.name == "expiry" {
					<-ctx.Done()
				}
				return tc.endpoint, tc.failure
			}
			if tc.name == "explicit" || tc.name == "neutral" {
				local.Policy.CountsFailure = func(err error) bool {
					if err != selection {
						t.Fatalf("classifier received %v", err)
					}
					return tc.name == "explicit"
				}
			}
			_, err := local.Call(ctx, Call{Method: "/echo", Params: lookup{}, Idempotent: true})
			if err == nil || err == governance.ErrOpen || received.Load() != 1 || selections != 1 {
				t.Fatal("local failure", err, received.Load(), selections)
			}
			if tc.failure != nil && err != tc.failure || tc.name == "expiry" && err != context.DeadlineExceeded {
				t.Fatal("wrong error", err)
			}
			// Local refusals neither erase nor add to the first failure
			// unless CountsFailure explicitly counts one.
			want := int32(1)
			if tc.name != "explicit" {
				if err := call(); err != HTTPError(503) {
					t.Fatal("counted local refusal", err)
				}
				want++
			}
			if err := call(); err != governance.ErrOpen || received.Load() != want {
				t.Fatal("wrong consecutive failure count", err, received.Load())
			}
		})
	}
}

// Context cancellation may reach the client's child after the parent
// deadline. Model that interval without relying on goroutine scheduling.
type pendingDeadline struct {
	context.Context
	at time.Time
}

func (c pendingDeadline) Deadline() (time.Time, bool) { return c.at, true }

func TestRPCDeadlineBeforeTransport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		parent, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		ctx := pendingDeadline{parent, time.Now().Add(time.Second)}
		breaker, _ := governance.NewBreaker(1, time.Minute)
		var calls int
		client := Client{
			Timeout: 5 * time.Second,
			Policy:  governance.Policy{Breaker: breaker},
			Next: func() (string, error) {
				time.Sleep(time.Second)
				return "http://peer.invalid", nil
			},
			Transport: probeTransport(func(*http.Request) (*http.Response, error) {
				calls++
				return nil, io.EOF
			}),
		}
		call := Call{Method: "/echo", Params: lookup{}}
		_, err := client.Call(ctx, call)
		if err != context.DeadlineExceeded || calls != 0 {
			t.Errorf("expired during selection: err=%v transport calls=%d", err, calls)
		}
		_, err = client.Call(t.Context(), call)
		if !errors.Is(err, io.EOF) || calls != 1 {
			t.Fatalf("local expiry changed circuit: err=%v transport calls=%d", err, calls)
		}
		if _, err = client.Call(t.Context(), call); err != governance.ErrOpen || calls != 1 {
			t.Fatalf("real failure did not open circuit: err=%v transport calls=%d", err, calls)
		}
	})
}
