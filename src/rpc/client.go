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

	"github.com/hyperf/hyperf-go/src/discovery"
	"github.com/hyperf/hyperf-go/src/governance"
	"github.com/hyperf/hyperf-go/src/telemetry"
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

type transportError struct{ error }

func (t transportError) Unwrap() error { return t.error }
func (c *Client) Call(ctx context.Context, call Call) (reply Reply, err error) {
	return c.call(ctx, call, nil)
}

// Validate typed results before finishing either span and before the breaker
// records the outcome. A contract error is a protocol failure, not a retry.
func (c *Client) call(ctx context.Context, call Call, validate func(json.RawMessage) error) (reply Reply, err error) {
	return c.invoke(ctx, call, validate, nil, nil)
}

// CallWithPool selects and reports a node for each attempt instead of using
// Client.Next. A nil backoff retains the fixed delay configured in Policy.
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
	if policy.CountsFailure == nil {
		policy.CountsFailure = dependencyFailure
	}
	err = policy.DoWithBackoff(ctx, call.Idempotent, transient, backoff, func(ctx context.Context, attempt int) (e error) {
		var endpoint string
		outcome := context.Canceled
		if pool == nil {
			endpoint, e = c.Next()
		} else {
			node, report, err := pool.Acquire()
			if err != nil {
				return err
			}
			defer func() { report(outcome) }()
			endpoint = node.URL
		}
		if e != nil {
			return e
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
			return errors.New("rpc: oversized or invalid request")
		}
		reply, e = c.post(child, endpoint, body, md)
		if e == nil && validate != nil {
			e = validate(reply.Result)
		}
		if pool != nil && ctx.Err() != context.Canceled {
			outcome = nil
			if ctx.Err() == context.DeadlineExceeded {
				outcome = context.DeadlineExceeded
			} else if dependencyFailure(e) {
				outcome = e
			}
		}
		return e
	})
	return reply, err
}
func (c *Client) post(ctx context.Context, endpoint string, body []byte, md telemetry.Meta) (Reply, error) {
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if e != nil {
		return Reply{}, e
	}
	if req.URL.User != nil || req.URL.Host == "" || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		return Reply{}, errors.New("rpc: invalid endpoint")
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
	res, e := transport.RoundTrip(req)
	if e != nil {
		return Reply{}, transportError{e}
	}
	defer res.Body.Close()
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
