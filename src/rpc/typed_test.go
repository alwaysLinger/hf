package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/governance"
	"github.com/huangdijia/hyperf-go/src/telemetry"
)

type lookup struct {
	ID    string `json:"id"`
	Limit uint8  `json:"limit"`
}
type page struct {
	Query lookup `json:"query"`
	Found bool   `json:"found"`
}

func TestTypedContract(t *testing.T) {
	s, _ := NewServer(time.Second, nil)
	var calls int
	h := func(ctx context.Context, p lookup) (page, error) {
		calls++
		if p.ID == "0" {
			return page{}, &Error{Code: 404, Message: "absent"}
		}
		if p.ID == "1" {
			return page{}, errors.New("private detail")
		}
		if p.ID == "2" {
			p.ID = "\xff"
		}
		return page{p, true}, nil
	}
	if err := Register(s, "/find", h); err != nil {
		t.Fatal(err)
	}
	if Register(s, "/find", h) == nil || Register[lookup, page](s, "/nil", nil) == nil {
		t.Fatal("invalid registration")
	}
	send := func(params string) Reply {
		return s.Dispatch(t.Context(), []byte(`{"jsonrpc":"2.0","method":"/find","id":7,"params":`+params+`}`))
	}
	for _, p := range []string{`{"limit":2,"id":"42"}`, `["42",2]`} {
		r := send(p)
		if r.Failure != nil || string(r.Result) != `{"query":{"id":"42","limit":2},"found":true}` {
			t.Fatalf("%+v", r)
		}
	}
	for _, p := range []string{`{"id":"42","Limit":1}`, `{"id":"42","limit":0,"extra":1}`, `{"id":"42","\u0069d":"4","limit":1}`, `{"id":"42"}`, `[]`, `[1,1]`, `["42",null]`, `["42",-1]`, `["42",256]`, `["42",2,0]`} {
		if r := send(p); r.Failure == nil || r.Failure.Code != InvalidParams {
			t.Fatalf("%s: %+v", p, r)
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
	if r := send(`["0",1]`); r.Failure == nil || r.Failure.Code != 404 {
		t.Fatal(r)
	}
	for _, p := range []string{`["1",1]`, `["2",1]`} {
		if r := send(p); r.Failure == nil || r.Failure.Code != InternalError || r.Failure.Message != "Internal error" {
			t.Fatal(r)
		}
	}
}

func TestTypedSchema(t *testing.T) {
	s, _ := NewServer(time.Second, nil)
	for i, err := range []error{
		Register(s, "scalar", func(context.Context, string) (page, error) { return page{}, nil }),
		Register(s, "map", func(context.Context, map[string]any) (page, error) { return page{}, nil }),
		Register(s, "noTag", func(context.Context, struct{ ID string }) (page, error) { return page{}, nil }),
		Register(s, "optional", func(context.Context, struct {
			ID string `json:"id,omitempty"`
		}) (page, error) {
			return page{}, nil
		}),
		Register(s, "custom", func(context.Context, lookup) (struct {
			At time.Time `json:"at"`
		}, error) {
			panic("unreachable")
		}),
		Register(s, "nullable", func(context.Context, *lookup) (page, error) { return page{}, nil }),
	} {
		if err == nil {
			t.Errorf("signature %d", i)
		}
	}
}

func TestTypedInvoke(t *testing.T) {
	var calls atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     string
			Params lookup
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID != "shop-1" || req.Params.ID != "42" {
			t.Error(req, err)
		}
		if calls.Add(1)%2 == 1 {
			w.WriteHeader(503)
			return
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%q,"result":{"query":{"id":"42","limit":2},"found":true}}`, req.ID)
	}))
	defer peer.Close()
	c := Client{Next: func() (string, error) { return peer.URL, nil }, Timeout: time.Second, Policy: governance.Policy{Attempts: 2}}
	ctx := telemetry.With(t.Context(), telemetry.Meta{RequestID: "shop-1"})
	ask := Invoke[lookup, page]
	p := lookup{"42", 2}
	value, err := ask(ctx, &c, "/find", p, true)
	if err != nil || value != (page{p, true}) || calls.Load() != 2 {
		t.Fatal(value, err, calls.Load())
	}
	if _, err = ask(ctx, &c, "/write", p, false); !errors.Is(err, HTTPError(503)) || calls.Load() != 3 {
		t.Fatal(err, calls.Load())
	}
	if _, err = ask(ctx, &c, "/find", lookup{"\xff", 2}, true); err == nil || calls.Load() != 3 {
		t.Fatal("corrupt UTF-8 sent")
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if _, err = ask(cancelled, &c, "/find", p, true); !errors.Is(err, context.Canceled) || calls.Load() != 3 {
		t.Fatal(err)
	}
	t.Log("503 retry for idempotent request only; cancellation and malformed input suppressed")
}

func TestTypedReply(t *testing.T) {
	for _, body := range []string{`null`, `{"query":{"id":"42","limit":1},"found":null}`, `{"query":{"id":"42","limit":1,"limit":2},"found":false}`, `{"query":{"id":"42","Limit":2},"found":false}`, `{"query":["42",2],"found":true}`, `[{},true]`} {
		peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%q,"result":%s}`, r.Header.Get("X-Request-ID"), body)
		}))
		c := Client{Next: func() (string, error) { return peer.URL, nil }, Timeout: time.Second}
		v, err := Invoke[lookup, page](t.Context(), &c, "/find", lookup{}, true)
		peer.Close()
		if v != (page{}) || !errors.Is(err, ErrProtocol) {
			t.Fatalf("%s %+v %v", body, v, err)
		}
	}
}

func TestTypedBreaker(t *testing.T) {
	var calls atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%q,"result":{"id":"42"}}`, r.Header.Get("X-Request-ID"))
	}))
	defer peer.Close()
	breaker, _ := governance.NewBreaker(1, time.Minute)
	rec := new(telemetry.Recorder)
	c := Client{Next: func() (string, error) { return peer.URL, nil }, Timeout: time.Second, Recorder: rec, Policy: governance.Policy{Attempts: 3, Breaker: breaker}}
	for _, want := range []error{ErrProtocol, governance.ErrOpen} {
		v, err := Invoke[lookup, lookup](t.Context(), &c, "/find", lookup{"42", 1}, true)
		if v != (lookup{}) || !errors.Is(err, want) {
			t.Fatal(v, err)
		}
	}
	if stats := rec.Snapshot(); calls.Load() != 1 || stats.Errors != 3 || stats.Calls != 3 {
		t.Fatal(stats, calls.Load())
	}
	t.Log("invalid result counted by caller and attempt; circuit opened without retry")
}
