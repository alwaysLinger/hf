package fake

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
)

// Reply describes either an HTTP response (status 200–599) or a transport
// failure (Err alone).
type Reply struct {
	Status int
	Header http.Header
	Body   []byte
	Err    error
}

// HTTPCall records a request and its result. Status is zero on failure.
// The URL, headers and request body may contain sensitive values.
type HTTPCall struct {
	Method string
	URL    string
	Header http.Header
	Body   []byte
	Status int
	Err    error
}

type requestKey struct{ method, target string }

// Transport is an in-memory http.RoundTripper. Concurrent calls take their
// replies in recording order, after the request body has been read.
type Transport struct {
	mu        sync.Mutex
	replies   map[requestKey][]Reply
	calls     []HTTPCall
	unmatched int
	exhausted int
}

var _ http.RoundTripper = (*Transport)(nil)

// NewTransport returns an isolated transport for use with http.Client.
func NewTransport() *Transport { return &Transport{} }

// Expect registers an ordered sequence for an exact method and absolute HTTP
// URL. Query order and escaping are significant. Each pair is registered once.
func (tr *Transport) Expect(method, target string, replies ...Reply) error {
	req, err := http.NewRequest(method, target, nil)
	if err != nil || method == "" || req.URL.Hostname() == "" ||
		(req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		return errors.New("fake: expected an HTTP method and absolute URL")
	}
	if len(replies) == 0 {
		return errors.New("fake: missing HTTP replies")
	}
	seq := make([]Reply, len(replies))
	for i, r := range replies {
		if r.Err != nil {
			if r.Status != 0 || r.Header != nil || r.Body != nil {
				return errors.New("fake: transport error cannot include a response")
			}
		} else if r.Status < 200 || r.Status > 599 {
			return errors.New("fake: invalid HTTP status")
		}
		r.Header = r.Header.Clone()
		r.Body = bytes.Clone(r.Body)
		seq[i] = r
	}
	key := requestKey{method, req.URL.String()}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if _, exists := tr.replies[key]; exists {
		return errors.New("fake: duplicate HTTP expectation")
	}
	if tr.replies == nil {
		tr.replies = make(map[requestKey][]Reply)
	}
	tr.replies[key] = seq
	return nil
}

type readError struct{ cause error }

func (e readError) Error() string { return "fake: cannot read request body" }
func (e readError) Unwrap() error { return e.cause }

const maxRequestBody = 1 << 20

func captureRequest(r *http.Request) HTTPCall {
	if r == nil {
		return HTTPCall{}
	}
	call := HTTPCall{Method: r.Method, Header: r.Header.Clone()}
	if r.URL != nil {
		call.URL = r.URL.String()
	}
	ctx := r.Context()
	call.Err = ctx.Err()
	if r.Body == nil {
		return call
	}
	closeBody := sync.OnceFunc(func() { _ = r.Body.Close() })
	defer closeBody()
	if call.Err != nil || r.URL == nil {
		return call
	}
	// Request.Body supports concurrent Close to interrupt a blocked Read.
	stop := context.AfterFunc(ctx, closeBody)
	defer stop()
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBody+1))
	switch {
	case ctx.Err() != nil:
		call.Err = ctx.Err()
	case err != nil:
		call.Err = readError{err}
	case len(body) > maxRequestBody:
		call.Err = errors.New("fake: request body exceeds 1 MiB")
	default:
		call.Body = body
	}
	return call
}

// RoundTrip records one attempt and always closes the request body. Canceled
// requests, read failures and bodies over 1 MiB leave the next reply available.
// Unmatched and excess requests return ErrUnexpectedCall without network I/O.
func (tr *Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	call := captureRequest(r)
	key := requestKey{call.Method, call.URL}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if call.Err == nil && r != nil {
		call.Err = r.Context().Err()
	}
	// Verify must see unexpected requests even when a body error prevents
	// consumption and the caller handles that error.
	seq, known := tr.replies[key]
	var reply Reply
	if len(seq) == 0 {
		if known {
			tr.exhausted++
		} else {
			tr.unmatched++
		}
		switch call.Err {
		case nil:
			call.Err = ErrUnexpectedCall
		case context.Canceled, context.DeadlineExceeded:
			// Keep the context error as the immediate result.
		default:
			call.Err = errors.Join(ErrUnexpectedCall, call.Err)
		}
	} else if call.Err == nil {
		reply = seq[0]
		seq[0] = Reply{}
		tr.replies[key] = seq[1:]
		call.Status, call.Err = reply.Status, reply.Err
	}
	tr.calls = append(tr.calls, call)
	if call.Err != nil {
		return nil, call.Err
	}
	if reply.Header == nil {
		reply.Header = make(http.Header)
	}
	return &http.Response{
		Status:        fmt.Sprintf("%d %s", reply.Status, http.StatusText(reply.Status)),
		StatusCode:    reply.Status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        reply.Header,
		Body:          io.NopCloser(bytes.NewReader(reply.Body)),
		ContentLength: int64(len(reply.Body)),
		Request:       r,
	}, nil
}

// Calls returns an independent snapshot, including failed attempts.
func (tr *Transport) Calls() []HTTPCall {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	calls := make([]HTTPCall, len(tr.calls))
	for i, call := range tr.calls {
		call.Header = call.Header.Clone()
		call.Body = bytes.Clone(call.Body)
		calls[i] = call
	}
	return calls
}

// Verify reports unmatched or excess calls and any remaining replies.
func (tr *Transport) Verify() error {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	remaining := 0
	for _, seq := range tr.replies {
		remaining += len(seq)
	}
	if tr.unmatched+tr.exhausted > 0 {
		return fmt.Errorf("%w: %d unmatched, %d excess, %d unused HTTP replies", ErrUnexpectedCall, tr.unmatched, tr.exhausted, remaining)
	}
	if remaining > 0 {
		return fmt.Errorf("fake: %d unused HTTP replies", remaining)
	}
	return nil
}
