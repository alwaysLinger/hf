package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/governance"
	"github.com/hyperf/hf/internal/errutil"
	"github.com/hyperf/hf/telemetry"
)

var ErrProtocol = errors.New("rpc: invalid or mismatched reply")

type HTTPError int

func (e HTTPError) Error() string { return fmt.Sprintf("rpc: HTTP %d", e) }

// Client borrows Transport. Configure it before concurrent use. Next is called
// for each attempt and must return a trusted URL including the RPC path.
type Client struct {
	Next      func() (string, error)
	Timeout   time.Duration
	Transport http.RoundTripper
	Policy    governance.Policy
	Recorder  *telemetry.Recorder
}
type Call struct {
	Method     string
	Params     any
	Idempotent bool
}

func transient(e error) bool {
	var status HTTPError
	if errors.As(e, &status) {
		return status == 502 || status == 503 || status == 504
	}
	var transport transportError
	return errors.As(e, &transport)
}

// Keep pre-transport errors opaque to retry and dependency classifiers.
// Callers and explicit CountsFailure policies receive the original error.
type unsentError struct{ error }

func (unsentError) CircuitNeutral() bool { return true }

func originalError(err error) error {
	if local, ok := err.(unsentError); ok {
		return local.error
	}
	return err
}

type transportError struct{ error }

func (t transportError) Unwrap() error { return t.error }
func (c *Client) Call(ctx context.Context, call Call) (reply Reply, err error) {
	return c.invoke(ctx, call, nil, nil, nil)
}

// CallWithPool selects and reports a node for each attempt instead of using
// Client.Next. A nil backoff retains the fixed delay configured in Policy.
// Pool retry settings can prefer an untried URL or avoid the last one.
// A reply received after the shared deadline cannot restore a node or close
// the circuit. A timeout does not establish whether the peer executed the call.
func (c *Client) CallWithPool(ctx context.Context, call Call, pool *discovery.Pool, backoff func(int) time.Duration) (Reply, error) {
	if pool == nil {
		return Reply{}, discovery.ErrInvalid
	}
	return c.invoke(ctx, call, nil, pool, backoff)
}

func dependencyFailure(err error) bool {
	var remote *Error
	return transient(err) || errors.Is(err, ErrProtocol) || errors.As(err, &remote) && (remote.Code == Timeout || remote.Code == InternalError)
}

func (c *Client) invoke(ctx context.Context, call Call, validate func(json.RawMessage) error, pool *discovery.Pool, backoff func(int) time.Duration) (reply Reply, err error) {
	if pool == nil && c.Next == nil || c.Timeout <= 0 || call.Method == "" || !telemetry.Current(ctx).Valid() {
		return reply, errors.New("rpc: invalid client or call")
	}
	params, err := json.Marshal(call.Params)
	if err != nil || len(params) == 0 || params[0] != '{' && params[0] != '[' {
		return reply, errors.New("rpc: object or array params required")
	}
	deadline := time.Now().Add(c.Timeout)
	if d := telemetry.Current(ctx).DeadlineMS; d > 0 && d < deadline.UnixMilli() {
		deadline = time.UnixMilli(d)
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	ctx, finish := c.Recorder.Begin(ctx, "client", call.Method)
	defer func() {
		if err != nil {
			finish("error")
		} else {
			finish("ok")
		}
	}()
	id := telemetry.Current(ctx).RequestID
	policy := c.Policy
	if classify := policy.CountsFailure; classify != nil {
		policy.CountsFailure = func(err error) bool { return classify(originalError(err)) }
	} else {
		policy.CountsFailure = dependencyFailure
	}
	// Keep the common case of up to three attempts local to this invocation.
	var prior [2]string
	history := prior[:0]
	err = policy.DoWithBackoff(ctx, call.Idempotent, transient, backoff, func(ctx context.Context, attempt int) (e error) {
		var endpoint string
		outcome := context.Canceled
		if pool == nil {
			endpoint, e = c.Next()
			if e != nil {
				return unsentError{e}
			}
		} else {
			node, report, err := pool.AcquireWithHistory(history)
			if err != nil {
				return err
			}
			defer func() { report(outcome) }()
			endpoint = node.URL
			if call.Idempotent && attempt < policy.Attempts {
				history = append(history, endpoint)
			}
		}
		child, end := c.Recorder.Begin(ctx, "attempt", call.Method)
		defer func() {
			if e != nil {
				end("error")
			} else {
				end("ok")
			}
		}()
		md := telemetry.Current(child)
		body, e := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": call.Method, "params": json.RawMessage(params), "id": id, "context": md})
		if e != nil || len(body) > MaxBytes {
			return unsentError{errors.New("rpc: oversized or invalid request")}
		}
		reply, e = c.post(child, endpoint, body, md)
		if _, local := e.(unsentError); local {
			return e
		}
		if e == nil && validate != nil {
			e = validate(reply.Result)
		}
		// Use the same deadline for the node and the attempt. The pool
		// treats explicit cancellation as neutral.
		if cause := errutil.ContextErr(ctx); cause != nil {
			outcome = cause
			return cause
		}
		if pool != nil {
			outcome = nil
			if dependencyFailure(e) {
				outcome = e
			}
		}
		return e
	})
	// The budget can also expire during synchronous attempt observers.
	if err == context.DeadlineExceeded || err == context.Canceled {
		return Reply{}, err
	}
	return reply, originalError(err)
}
func (c *Client) post(ctx context.Context, endpoint string, body []byte, md telemetry.Meta) (Reply, error) {
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if e != nil {
		return Reply{}, unsentError{e}
	}
	if req.URL.User != nil || req.URL.Host == "" || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		return Reply{}, unsentError{errors.New("rpc: invalid endpoint")}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Traceparent", md.Traceparent)
	req.Header.Set("X-Request-ID", md.RequestID)
	// Never follow redirects with an RPC payload or silently replay POST bodies.
	req.GetBody = nil
	transport := c.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	if err := errutil.ContextErr(ctx); err != nil {
		return Reply{}, unsentError{err}
	}
	res, e := transport.RoundTrip(req)
	if e != nil {
		return Reply{}, transportError{e}
	}
	defer res.Body.Close()
	if cause := errutil.ContextErr(ctx); cause != nil {
		return Reply{}, cause
	}
	raw, e := io.ReadAll(io.LimitReader(res.Body, MaxBytes+1))
	if e != nil {
		return Reply{}, transportError{e}
	}
	if res.StatusCode != 200 {
		return Reply{}, HTTPError(res.StatusCode)
	}
	return DecodeReply(raw, md)
}

// DecodeReply requires the original string request ID and exactly one result
// or typed error. Missing peer trace metadata is allowed for older PHP servers.
func DecodeReply(raw []byte, expected telemetry.Meta) (Reply, error) {
	return DecodeReplyFor(raw, expected.RequestID, expected)
}

// DecodeReplyFor permits a distinct JSON-RPC call ID and trace request ID.
func DecodeReplyFor(raw []byte, callID string, expected telemetry.Meta) (Reply, error) {
	fields, e := Object(raw)
	var id string
	if e != nil || string(fields["jsonrpc"]) != `"2.0"` || json.Unmarshal(fields["id"], &id) != nil || id != callID || id == "" || (fields["result"] == nil) == (fields["error"] == nil) {
		return Reply{}, ErrProtocol
	}
	m, e := meta(fields["context"])
	if e != nil || m.RequestID != "" && expected.RequestID != "" && m.RequestID != expected.RequestID || m.Traceparent != "" && expected.Traceparent != "" && (!expected.Valid() || m.Traceparent[:35] != expected.Traceparent[:35]) {
		return Reply{}, ErrProtocol
	}
	reply := Reply{Version: "2.0", ID: fields["id"], Meta: m, Result: fields["result"]}
	if b := fields["error"]; b != nil {
		obj, err := Object(b)
		var f Error
		if err != nil || json.Unmarshal(obj["code"], &f.Code) != nil || f.Code == 0 || json.Unmarshal(obj["message"], &f.Message) != nil || f.Message == "" {
			return Reply{}, ErrProtocol
		}
		f.Data = obj["data"]
		reply.Failure = &f
		return reply, &f
	}
	return reply, nil
}
