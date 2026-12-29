package fake_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/hftest/fake"
)

const target = "https://example.test/orders?b=secret-query&a=x%20y"

func expect(t *testing.T, tr *fake.Transport, method, url string, replies ...fake.Reply) {
	t.Helper()
	if err := tr.Expect(method, url, replies...); err != nil {
		t.Fatal(err)
	}
}

func TestTransportSequence(t *testing.T) {
	tr := fake.NewTransport()
	client := &http.Client{Transport: tr}
	lost := errors.New("lost connection")
	reply := fake.Reply{Status: 503, Header: http.Header{"X-Test": {"original"}}, Body: []byte("retry")}
	replies := []fake.Reply{reply, reply, {Err: lost}}
	replies[1].Status = 200
	expect(t, tr, "POST", target, replies...)
	replies[0].Status = 400
	reply.Header["X-Test"][0], reply.Body[0] = "changed", 'X'
	for _, status := range []int{503, 200} {
		req, err := http.NewRequestWithContext(t.Context(), "POST", target, strings.NewReader("secret-body"))
		if err != nil {
			t.Fatal("cannot construct test request")
		}
		req.Header.Set("Authorization", "secret-token")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal("expected HTTP response")
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != status || res.Header.Get("X-Test") != "original" || string(body) != "retry" {
			t.Fatal("reply was not independent")
		}
		req.Header.Set("Authorization", "changed")
		res.Header.Set("X-Test", "changed")
	}
	if _, err := client.Post(target, "text/plain", nil); !errors.Is(err, lost) {
		t.Fatal("expected preset network error")
	}
	calls := tr.Calls()
	if len(calls) != 3 || calls[0].Status != 503 || calls[1].Status != 200 ||
		!errors.Is(calls[2].Err, lost) || calls[2].Status != 0 || tr.Verify() != nil {
		t.Fatal("incorrect recorded sequence")
	}
	calls[0].Body[0] = 0
	calls[0].Header["Authorization"][0] = "changed"
	first := tr.Calls()[0]
	if first.Method != "POST" || first.URL != target || first.Header.Get("Authorization") != "secret-token" || string(first.Body) != "secret-body" {
		t.Fatal("snapshot changed")
	}
	if _, err := client.Post(target, "text/plain", nil); !errors.Is(err, fake.ErrUnexpectedCall) {
		t.Fatal("unexpected extra call accepted")
	}
	if err := tr.Verify(); !errors.Is(err, fake.ErrUnexpectedCall) || strings.Contains(err.Error(), "secret") {
		t.Fatal("extra call not reported safely")
	}
}

func TestTransportConfig(t *testing.T) {
	tr := fake.NewTransport()
	good := fake.Reply{Status: 200}
	bad := errors.New("secret-error")
	for _, r := range []fake.Reply{
		{}, {Status: 199}, {Status: 600}, {Status: 200, Err: bad},
		{Body: []byte("secret-body"), Err: bad}, {Header: http.Header{"X": {"secret-value"}}, Err: bad},
	} {
		if err := tr.Expect("GET", target, good, r); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("accepted or disclosed invalid reply")
		}
	}
	if tr.Expect("GET", target) == nil || tr.Expect("", target, good) == nil || tr.Expect("bad method", target, good) == nil ||
		tr.Expect("GET", "/relative", good) == nil || tr.Expect("GET", "https://", good) == nil {
		t.Fatal("invalid expectation accepted")
	}
	expect(t, tr, "GET", target, good)
	if err := tr.Expect("GET", target, good); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("accepted or disclosed duplicate expectation")
	}
}

func TestTransportVerify(t *testing.T) {
	tr, other := fake.NewTransport(), fake.NewTransport()
	c, c2 := &http.Client{Transport: tr}, &http.Client{Transport: other}
	expect(t, tr, "GET", target, fake.Reply{Status: 200})
	expect(t, other, "GET", target, fake.Reply{Status: 302, Header: http.Header{"Location": {"/redirect"}}})
	if err := tr.Verify(); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("missing call not reported safely")
	}
	if _, err := c2.Get(target); !errors.Is(err, fake.ErrUnexpectedCall) || !errors.Is(other.Verify(), fake.ErrUnexpectedCall) {
		t.Fatal("unregistered redirect was not reported")
	}
	if calls := other.Calls(); len(calls) != 2 || calls[1].URL != "https://example.test/redirect" || len(tr.Calls()) != 0 {
		t.Fatal("clients did not stay isolated")
	}
	for _, wrong := range []string{"https://example.test/orders?a=x%20y&b=secret-query", strings.Replace(target, "%20", "+", 1)} {
		if _, err := c.Get(wrong); !errors.Is(err, fake.ErrUnexpectedCall) {
			t.Fatal("raw query did not match")
		}
	}
	if _, err := c.Post(target, "text/plain", nil); !errors.Is(err, fake.ErrUnexpectedCall) {
		t.Fatal("wrong method accepted")
	}
	res, err := c.Get(target)
	if err != nil || res.StatusCode != 200 {
		t.Fatal("an unmatched request consumed a reply")
	}
	res.Body.Close()
	if err := tr.Verify(); !errors.Is(err, fake.ErrUnexpectedCall) || strings.Contains(err.Error(), "secret") {
		t.Fatal("Verify lost earlier unexpected calls")
	}

	// A failed body read must not hide the unexpected URL from Verify.
	unregistered := fake.NewTransport()
	fail := errors.New("secret-reader")
	r, _ := http.NewRequest("POST", target, brokenReader{fail})
	_, err = unregistered.RoundTrip(r)
	for _, got := range []error{err, unregistered.Calls()[0].Err} {
		if !errors.Is(got, fail) || !errors.Is(got, fake.ErrUnexpectedCall) || strings.Contains(got.Error(), "secret") {
			t.Fatal("expected both the read error and the unexpected call without disclosing the body")
		}
	}
	if err := unregistered.Verify(); !errors.Is(err, fake.ErrUnexpectedCall) || strings.Contains(err.Error(), "secret") {
		t.Fatal("unregistered request with a broken body was not reported safely")
	}
}

type transportBody struct {
	io.Reader
	closed int
}

func (b *transportBody) Close() error { b.closed++; return nil }

type brokenReader struct{ err error }

func (b brokenReader) Read([]byte) (int, error) { return 0, b.err }

type blockedBody struct {
	*io.PipeReader
	started chan struct{}
	closes  atomic.Int32
}

func (b *blockedBody) Read(p []byte) (int, error) {
	close(b.started)
	return b.PipeReader.Read(p)
}

func (b *blockedBody) Close() error {
	b.closes.Add(1)
	return b.PipeReader.Close()
}

func TestTransportBody(t *testing.T) {
	tr := fake.NewTransport()
	expect(t, tr, "POST", target, fake.Reply{Status: 200})
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	fail := errors.New("secret-reader")
	for _, tc := range []struct {
		ctx    context.Context
		reader io.Reader
		want   error
	}{
		{canceled, brokenReader{fail}, context.Canceled},
		{t.Context(), brokenReader{fail}, fail},
		{t.Context(), bytes.NewReader(make([]byte, (1<<20)+1)), nil},
	} {
		b := &transportBody{Reader: tc.reader}
		r, _ := http.NewRequestWithContext(tc.ctx, "POST", target, b)
		r.Header = nil
		if res, err := tr.RoundTrip(r); res != nil || err == nil || tc.want != nil && !errors.Is(err, tc.want) ||
			strings.Contains(err.Error(), "secret") || b.closed != 1 {
			t.Fatal("expected safe request error and body cleanup")
		}
	}
	// A canceled read must be unblocked by Close even if the sender never writes.
	reader, writer := io.Pipe()
	defer writer.Close()
	timeout, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	ctx, cancelRead := context.WithCancel(timeout)
	defer cancelRead()
	blocked := &blockedBody{PipeReader: reader, started: make(chan struct{})}
	r, _ := http.NewRequestWithContext(ctx, "POST", target, blocked)
	done := make(chan error, 1)
	go func() { _, err := tr.RoundTrip(r); done <- err }()
	select {
	case <-blocked.started:
		cancelRead()
	case <-timeout.Done():
		t.Fatal("read never started")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || blocked.closes.Load() != 1 {
			t.Fatal("lost cancellation or incorrect request body cleanup")
		}
	case <-timeout.Done():
		t.Fatal("read remained blocked")
	}
	b := &transportBody{Reader: bytes.NewReader(make([]byte, 1<<20))}
	r, _ = http.NewRequestWithContext(t.Context(), "POST", target, b)
	res, err := tr.RoundTrip(r)
	if err != nil || res.StatusCode != 200 || b.closed != 1 || res.Header == nil || tr.Verify() != nil {
		t.Fatal("invalid requests consumed the reply or the size limit rejected exactly 1 MiB")
	}
	res.Body.Close()
	calls := tr.Calls()
	if len(calls) != 5 || len(calls[4].Body) != 1<<20 || calls[2].Err == nil || len(calls[2].Body) > 1<<20 {
		t.Fatal("invalid body records")
	}
	for _, url := range []string{"", target, "https://example.test/other"} {
		b := &transportBody{Reader: strings.NewReader("secret-body")}
		r, _ := http.NewRequest("POST", url, b)
		if url == "" {
			r.URL = nil
		}
		if _, err := tr.RoundTrip(r); !errors.Is(err, fake.ErrUnexpectedCall) || strings.Contains(err.Error(), "secret") || b.closed != 1 {
			t.Error("unexpected call leaked data or failed to close body")
		}
	}
}

func TestTransportConcurrent(t *testing.T) {
	tr := fake.NewTransport()
	replies := make([]fake.Reply, 16)
	for i := range replies {
		replies[i].Status = 200 + i
	}
	expect(t, tr, "GET", target, replies...)
	var wg sync.WaitGroup
	for range replies {
		wg.Go(func() {
			r, _ := http.NewRequest("GET", target, nil)
			res, err := tr.RoundTrip(r)
			if err != nil {
				t.Error("request failed")
				return
			}
			res.Body.Close()
			_ = tr.Calls()
			_ = tr.Verify()
		})
	}
	wg.Wait()
	calls := tr.Calls()
	if len(calls) != len(replies) || tr.Verify() != nil {
		t.Fatal("lost calls")
	}
	for i, call := range calls {
		if call.Status != replies[i].Status {
			t.Fatal("wrong sequence order")
		}
	}
}
