package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/governance"
	"github.com/huangdijia/hyperf-go/src/telemetry"
)

func fixture(t *testing.T) *Server {
	t.Helper()
	s, e := NewServer(time.Second, &telemetry.Recorder{})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Handle("/echo", func(ctx context.Context, b json.RawMessage) (any, error) { return b, nil }); e != nil {
		t.Fatal(e)
	}
	s.Handle("/bad", func(context.Context, json.RawMessage) (any, error) { panic("private") })
	s.Handle("/sleep", func(ctx context.Context, _ json.RawMessage) (any, error) { <-ctx.Done(); return nil, ctx.Err() })
	s.Handle("/fail", func(context.Context, json.RawMessage) (any, error) {
		return nil, &Error{Code: 404, Message: "missing", Data: json.RawMessage(`{"reason":"absent"}`)}
	})
	return s
}
func TestDispatch(t *testing.T) {
	s := fixture(t)
	if s.Handle("/echo", func(context.Context, json.RawMessage) (any, error) { return nil, nil }) == nil {
		t.Fatal("overwritten method")
	}
	for _, tc := range []struct {
		input string
		code  int
	}{
		{`{`, ParseError}, {`[]`, InvalidRequest},
		{`{"id":1,"method":"/echo","id":2,"params":[],"jsonrpc":"2.0"}`, InvalidRequest},
		{`{"id":1,"method":"/none","params":[],"jsonrpc":"2.0"}`, MethodNotFound},
		{`{"id":1,"method":"/bad","params":[],"jsonrpc":"2.0"}`, InternalError},
		{`{"id":1,"method":"/echo","params":1,"jsonrpc":"2.0"}`, InvalidParams},
		{`{"id":1,"method":"/echo","params":[],"jsonrpc":"2.0","context":{"deadline_ms":1}}`, Timeout},
	} {
		r := s.Dispatch(t.Context(), []byte(tc.input))
		if r.Failure == nil || r.Failure.Code != tc.code || strings.Contains(r.Failure.Message, "private") {
			t.Fatal(tc, r)
		}
	}
	r := s.Dispatch(t.Context(), []byte(`{"jsonrpc":"2.0","id":9007199254740993,"method":"/echo","params":[0,false,null],"context":[]}`))
	if string(r.ID) != "9007199254740993" || string(r.Result) != `[0,false,null]` {
		t.Fatal(r)
	}
}
func TestReplyContract(t *testing.T) {
	for _, bad := range []string{`"id":"z","result":null`, `"id":"x","error":{}`, `"id":"x","error":null,"result":1`, `"id":"x","result":1,"result":2`, `"id":"x","result":1,"context":{"request_id":"z"}`} {
		if _, err := DecodeReply([]byte(`{"jsonrpc":"2.0",`+bad+`}`), telemetry.Meta{RequestID: "x"}); !errors.Is(err, ErrProtocol) {
			t.Fatal(bad, err)
		}
	}
}
func TestTransportAndTrace(t *testing.T) {
	s := fixture(t)
	var sockets, attempts atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		if r.Header.Get("X-Request-ID") != "request-42" {
			t.Error("correlation lost")
		}
		s.ServeHTTP(w, r)
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			sockets.Add(1)
		}
	}
	server.Start()
	defer server.Close()
	c := Client{Next: func() (string, error) { return server.URL, nil }, Timeout: time.Second, Recorder: s.recorder, Policy: governance.Policy{Attempts: 3}}
	ctx := telemetry.With(t.Context(), telemetry.Meta{RequestID: "request-42"})
	reply, err := c.Call(ctx, Call{"/echo", map[string]string{"n": "9007199254740993"}, true})
	if err != nil || string(reply.Result) != `{"n":"9007199254740993"}` || attempts.Load() != 2 {
		t.Fatal(reply, err)
	}
	log := s.recorder.Snapshot()
	if log.Calls != 4 || log.Errors != 1 || log.Spans[1].Parent != log.Spans[2].Trace || log.Spans[2].Parent != log.Spans[3].Trace {
		t.Fatal(log)
	}
	_, err = c.Call(ctx, Call{"/fail", []int{}, true})
	var f *Error
	if !errors.As(err, &f) || f.Code != 404 || string(f.Data) != `{"reason":"absent"}` || attempts.Load() != 3 || sockets.Load() != 1 {
		t.Fatal(err, sockets.Load())
	}
	server.CloseClientConnections()
	if _, err = c.Call(ctx, Call{"/echo", []int{1}, true}); err != nil || sockets.Load() != 2 {
		t.Fatal(err, sockets.Load())
	}
	c.Timeout = 50 * time.Millisecond
	_, err = c.Call(ctx, Call{"/sleep", []int{}, true})
	if !errors.Is(err, context.DeadlineExceeded) && (!errors.As(err, &f) || f.Code != Timeout) {
		t.Fatal(err)
	}
	if attempts.Load() != 5 {
		t.Fatal(attempts.Load())
	}
	t.Log("503 retried once, business error and deadline never retried, pooled connection reused then reconnected, three linked spans")
}
func TestWriteAndRedirect(t *testing.T) {
	for _, status := range []int{307, 503} {
		var n atomic.Int32
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n.Add(1)
			w.Header().Set("Location", "/other")
			w.WriteHeader(status)
		}))
		c := Client{Next: func() (string, error) { return s.URL, nil }, Timeout: time.Second, Policy: governance.Policy{Attempts: 3}}
		_, e := c.Call(t.Context(), Call{"/write", []string{}, false})
		s.Close()
		if !errors.Is(e, HTTPError(status)) || n.Load() != 1 {
			t.Fatal(fmt.Sprint(e, n.Load()))
		}
	}
}
func TestHeadersAndLargeReplies(t *testing.T) {
	s := fixture(t)
	body := []byte(`{"id":"call","jsonrpc":"2.0","method":"/echo","params":[]}`)
	if _, e := DecodeReply(s.Respond(t.Context(), body), telemetry.Meta{RequestID: "call"}); e != nil {
		t.Fatal(e)
	}
	req := httptest.NewRequest("POST", "/", nil)
	req.Header.Set("X-Request-ID", "trace-id")
	req.Header.Set("traceparent", "00-1234567890abcdef1234567890abcdef-0123456789abcdef-01")
	if _, e := DecodeReplyFor(s.RespondHTTP(req, body), "call", telemetry.Meta{RequestID: "trace-id", Traceparent: req.Header.Get("traceparent")}); e != nil {
		t.Fatal(e)
	}
	req.Header.Add("X-Request-ID", "other")
	if !strings.Contains(string(s.RespondHTTP(req, body)), "-32602") {
		t.Fatal("ambiguous header")
	}
	s.Handle("/large", func(context.Context, json.RawMessage) (any, error) { return strings.Repeat("x", MaxBytes), nil })
	if !strings.Contains(string(s.Respond(t.Context(), []byte(strings.Replace(string(body), "/echo", "/large", 1)))), "-32603") || s.recorder.Snapshot().Errors != 1 {
		t.Fatal("oversized response")
	}
}
