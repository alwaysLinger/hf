package elasticsearch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBulkProtocol(t *testing.T) {
	docs := []Document{{"1", 2, json.RawMessage("{\n\"x\":1}")}, {"2", 3, json.RawMessage(`{"x":2}`)}}
	var calls int
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/orders/_bulk" || r.Header.Get("Content-Type") != "application/x-ndjson" {
			t.Error(r.URL.Path)
		}
		var b strings.Builder
		io.Copy(&b, r.Body)
		if !strings.HasSuffix(b.String(), "\n") || strings.Count(b.String(), "\n") != 4 || !strings.Contains(b.String(), `"version_type":"external"`) {
			t.Error(b.String())
		}
		switch calls {
		case 1:
			w.Write([]byte(`{"errors":true,"items":[{"index":{"_id":"1","status":201}},{"index":{"_id":"2","status":429,"error":{"type":"es_rejected_execution_exception"}}}]}`))
		case 2:
			w.Write([]byte(`{"errors":false,"items":[]}`))
		case 3:
			w.Write([]byte(`{"errors":false,"items":[{"index":{"_id":"2","status":201}},{"index":{"_id":"1","status":201}}]}`))
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer s.Close()
	c, err := New(s.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r, err := c.Bulk(t.Context(), "orders", docs)
	if !errors.Is(err, ErrPartial) || len(r) != 2 || !r[0].OK() || r[1].Status != 429 || r[1].Stale() {
		t.Fatal(r, err)
	}
	for range 3 {
		if r, err = c.Bulk(t.Context(), "orders", docs); err == nil || r != nil {
			t.Fatal(r, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = c.Bulk(ctx, "orders", docs); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, index := range []string{"*", "orders,other", "..", "x/_delete_by_query", "x?", "Orders"} {
		if _, err = c.Bulk(t.Context(), index, docs); !errors.Is(err, ErrName) {
			t.Fatal(index)
		}
	}
}

type transport struct{ closed bool }

func (t *transport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("unused")
}
func (t *transport) CloseIdleConnections() { t.closed = true }
func TestClientOwnership(t *testing.T) {
	tr := new(transport)
	c, err := New("http://localhost", &http.Client{Transport: tr})
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if tr.closed {
		t.Fatal("caller-owned transport closed")
	}
	c, err = New("http://localhost", nil)
	if err != nil {
		t.Fatal(err)
	}
	c.client.Transport = tr
	c.Close()
	if !tr.closed {
		t.Fatal("leaked private transport")
	}
	for _, endpoint := range []string{"/tmp", "http://", "https://usr@example.net", "ftp://server", "http://example.org?x=1"} {
		if _, err = New(endpoint, nil); err == nil {
			t.Fatal(endpoint)
		}
	}
}
