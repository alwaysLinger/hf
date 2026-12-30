// Package rpc implements Hyperf single-call JSON-RPC 2.0 and multiplex.default.
// Each server has an independent registry of explicitly enabled methods.
package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hyperf/hf/invocation"
	"github.com/hyperf/hf/telemetry"
)

const MaxBytes = 1 << 20
const (
	ParseError     = -32700
	InvalidRequest = -32600
	MethodNotFound = -32601
	InvalidParams  = -32602
	InternalError  = -32603
	Timeout        = -32001
)

type Error struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Error) Error() string { return fmt.Sprintf("rpc: %d %s", e.Code, e.Message) }

type Reply struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Failure *Error          `json:"error,omitempty"`
	Meta    telemetry.Meta  `json:"context"`
}
type Handler func(context.Context, json.RawMessage) (any, error)
type Server struct {
	mu        sync.RWMutex
	routes    map[string]Handler
	tcpDrain  callDrain
	httpDrain callDrain
	timeout   time.Duration
	recorder  *telemetry.Recorder
}

func NewServer(timeout time.Duration, r *telemetry.Recorder) (*Server, error) {
	if timeout <= 0 {
		return nil, errors.New("rpc: positive timeout required")
	}
	return &Server{routes: map[string]Handler{}, timeout: timeout, recorder: r}, nil
}
func (s *Server) Handle(method string, h Handler) error {
	if method == "" || h == nil {
		return errors.New("rpc: method and handler required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.routes[method] != nil {
		return errors.New("rpc: duplicate method")
	}
	s.routes[method] = h
	return nil
}

// Object decodes exact field names without folding case or accepting duplicate keys.
func Object(b []byte) (map[string]json.RawMessage, error) {
	if len(b) > MaxBytes || !json.Valid(b) || !utf8.Valid(b) {
		return nil, ErrProtocol
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return nil, ErrProtocol
	}
	obj := map[string]json.RawMessage{}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return nil, ErrProtocol
		}
		name, ok := k.(string)
		if !ok || obj[name] != nil {
			return nil, ErrProtocol
		}
		var val json.RawMessage
		if err := d.Decode(&val); err != nil {
			return nil, ErrProtocol
		}
		obj[name] = val
	}
	return obj, nil
}
func validID(b json.RawMessage) bool {
	if len(b) == 0 || len(b) > 512 {
		return false
	}
	if b[0] == '"' {
		return true
	}
	_, err := strconv.ParseInt(string(b), 10, 64)
	return err == nil
}
func meta(raw json.RawMessage) (telemetry.Meta, error) {
	var m telemetry.Meta
	if raw == nil || bytes.Equal(bytes.TrimSpace(raw), []byte("[]")) {
		return m, nil
	}
	fields, err := Object(raw)
	if err != nil {
		return m, err
	}
	for k, target := range map[string]any{"request_id": &m.RequestID, "traceparent": &m.Traceparent, "deadline_ms": &m.DeadlineMS} {
		if field := fields[k]; field != nil && (string(field) == "null" || json.Unmarshal(field, target) != nil) {
			return m, ErrProtocol
		}
	}
	if !m.Valid() {
		return m, ErrProtocol
	}
	return m, nil
}

// public identifies an explicit handler error, independently of its code.
func invoke(ctx context.Context, call func() (any, error)) (out json.RawMessage, failure *Error, public bool) {
	defer func() {
		if recover() != nil {
			out = nil
			failure = &Error{Code: InternalError, Message: "Internal error"}
		}
	}()
	result, err := call()
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		return nil, &Error{Code: Timeout, Message: "Deadline exceeded"}, false
	}
	if err != nil {
		var f *Error
		if errors.As(err, &f) && f != nil && f.Code != 0 && f.Message != "" {
			return nil, f, true
		}
		return nil, &Error{Code: InternalError, Message: "Internal error"}, false
	}
	buf, err := json.Marshal(result)
	if err != nil {
		return nil, &Error{Code: InternalError, Message: "Result encoding failed"}, false
	}
	return buf, nil, false
}

func (s *Server) Dispatch(parent context.Context, body []byte) (res Reply) {
	return s.dispatch(parent, body, nil)
}

// Preserve validation, correlation and telemetry even for a refused TCP call.
func (s *Server) dispatch(parent context.Context, body []byte, refusal *Error) (res Reply) {
	res.Version = "2.0"
	fail := func(code int, msg string) Reply { res.Failure = &Error{Code: code, Message: msg}; return res }
	if len(body) > MaxBytes {
		return fail(InvalidRequest, "Request too large")
	}
	if !utf8.Valid(body) || !json.Valid(body) {
		return fail(ParseError, "Parse error")
	}
	obj, err := Object(body)
	var method string
	if err != nil || string(obj["jsonrpc"]) != `"2.0"` || !validID(obj["id"]) || json.Unmarshal(obj["method"], &method) != nil || method == "" {
		return fail(InvalidRequest, "Invalid request")
	}
	res.ID = obj["id"]
	md, err := meta(obj["context"])
	if err != nil {
		return fail(InvalidParams, "Invalid context")
	}
	if headers, ok := parent.Value(headerKey{}).(http.Header); ok {
		for k, field := range map[string]*string{"X-Request-ID": &md.RequestID, "Traceparent": &md.Traceparent} {
			values := headers.Values(k)
			if len(values) == 0 {
				continue
			}
			if len(values) != 1 || values[0] == "" || *field != "" && *field != values[0] {
				return fail(InvalidParams, "Conflicting metadata")
			}
			*field = values[0]
		}
		if !md.Valid() {
			return fail(InvalidParams, "Invalid metadata")
		}
	}
	// In-process calls can inherit correlation already verified by their
	// caller. Explicit protocol fields retain priority and conflict checks.
	if local := telemetry.Current(parent); local.Valid() {
		if md.RequestID == "" {
			md.RequestID = local.RequestID
		}
		if md.Traceparent == "" {
			md.Traceparent = local.Traceparent
		}
	}
	if md.RequestID == "" {
		var name string
		if json.Unmarshal(res.ID, &name) == nil && (telemetry.Meta{RequestID: name}).Valid() {
			md.RequestID = name
		}
	}
	deadline := time.Now().Add(s.timeout)
	if md.DeadlineMS > 0 && md.DeadlineMS < deadline.UnixMilli() {
		deadline = time.UnixMilli(md.DeadlineMS)
	}
	ctx, cancel := context.WithDeadline(telemetry.With(parent, md), deadline)
	defer cancel()
	s.mu.RLock()
	h := s.routes[method]
	s.mu.RUnlock()
	if h == nil {
		method = "unknown"
	}
	ctx, end := s.recorder.Begin(ctx, "server", method)
	defer func() {
		if res.Failure != nil {
			end("error")
		} else {
			end("ok")
		}
	}()
	res.Meta = telemetry.Current(ctx)
	if ctx.Err() != nil {
		return fail(Timeout, "Deadline exceeded")
	}
	if h == nil {
		return fail(MethodNotFound, "Method not found")
	}
	p := obj["params"]
	if len(p) == 0 || p[0] != '[' && p[0] != '{' {
		return fail(InvalidParams, "Invalid params")
	}
	if refusal != nil {
		res.Failure = refusal
		return res
	}
	ctx, scope := invocation.Begin(ctx, invocation.RPC, method)
	// Keep the invocation alive through result encoding. Close before the
	// telemetry defer determines the final outcome. Never expose cleanup errors.
	defer func() {
		if scope.Close() != nil && res.Failure == nil {
			res.Result = nil
			res.Failure = &Error{Code: InternalError, Message: "Internal error"}
		}
	}()
	res.Result, res.Failure, _ = invoke(ctx, func() (any, error) { return h(ctx, p) })
	// Metadata, ID and fixed fields fit within 4 KiB. Check the whole
	// reply near the limit, or when a user-provided error contains raw JSON.
	if res.Failure != nil || len(res.Result) > MaxBytes-4096 {
		if b, e := json.Marshal(res); e != nil || len(b) > MaxBytes {
			res.Result = nil
			return fail(InternalError, "Invalid response")
		}
	}
	return res
}

func (s *Server) Respond(ctx context.Context, body []byte) []byte {
	return encodeReply(s.Dispatch(ctx, body))
}

func encodeReply(reply Reply) []byte {
	b, e := json.Marshal(reply)
	if e == nil && len(b) <= MaxBytes {
		return b
	}
	reply.Result = nil
	reply.Failure = &Error{Code: InternalError, Message: "Invalid response"}
	b, _ = json.Marshal(reply)
	return b
}

type headerKey struct{}

// RespondHTTP merges the request headers with Hyperf body context.
func (s *Server) RespondHTTP(r *http.Request, body []byte) []byte {
	return s.Respond(context.WithValue(r.Context(), headerKey{}, r.Header), body)
}

// BeginHTTPDrain permanently rejects new POSTs to ServeHTTP with HTTP 503.
// It does not affect ServeTCP, Dispatch, Respond or RespondHTTP.
// Admission occurs after reading the request body. Repeated calls return the
// same channel, closed when all admitted responses have finished writing or
// been abandoned. This does not wait for uploads, rejections or peer receipt.
//
// Wait with a deadline outside handlers, then shut down the HTTP server.
func (s *Server) BeginHTTPDrain() <-chan struct{} {
	return s.httpDrain.begin()
}

func rejectHTTPDrain(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "shutting down", http.StatusServiceUnavailable)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	if s.httpDrain.draining() {
		rejectHTTPDrain(w)
		return
	}
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBytes))
	if e != nil {
		var oversized *http.MaxBytesError
		if errors.As(e, &oversized) {
			w.WriteHeader(413)
		} else {
			w.WriteHeader(400)
		}
		return
	}
	if s.httpDrain.admit(nil) != nil {
		rejectHTTPDrain(w)
		return
	}
	defer s.httpDrain.finish()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(s.RespondHTTP(r, body))
}
