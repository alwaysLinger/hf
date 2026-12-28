package sentry

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/telemetry"
)

// Compare the wire fields after removing the independently generated event IDs.
func transactionFields(t *testing.T, c *Client) object {
	t.Helper()
	if len(c.pending) == 0 {
		t.Fatal("missing transaction")
	}
	e := <-c.pending
	lines := bytes.Split(e.body, []byte{'\n'})
	var header struct {
		ID     string    `json:"event_id"`
		SentAt time.Time `json:"sent_at"`
	}
	var item struct {
		Type        string
		ContentType string `json:"content_type"`
		Length      int
	}
	var payload object
	if e.checkIn || len(lines) != 4 || len(lines[3]) != 0 || json.Unmarshal(lines[0], &header) != nil ||
		json.Unmarshal(lines[1], &item) != nil || json.Unmarshal(lines[2], &payload) != nil ||
		item.Type != "transaction" || item.ContentType != "application/json" || item.Length != len(lines[2]) ||
		header.SentAt.IsZero() || len(header.ID) != 32 || payload["event_id"] != header.ID {
		t.Fatal("invalid transaction envelope")
	}
	if _, err := hex.DecodeString(header.ID); err != nil {
		t.Fatal(err)
	}
	delete(payload, "event_id")
	return payload
}

func TestSentryTransactionEncodingParity(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 1, time.UTC)
	end := start.Add(time.Second)
	for _, tc := range []struct {
		name, requestID string
		info            transactionInfo
		spans           []object
		ok              bool
	}{
		{"route", "private", transactionInfo{name: "/items/{id}", op: "http.server", method: "GET"}, []object{}, true},
		{"fallback", "private", transactionInfo{name: "http.server", op: "http.server"}, []object{}, false},
		{"operation", "job-1", transactionInfo{name: "checkout", op: "operation"}, []object{
			{"op": "sql", "status": "ok", "timestamp": end},
			{"op": "redis", "status": "internal_error", "start_timestamp": start},
		}, false},
		{"empty ID", "", transactionInfo{name: "checkout", op: "operation"}, []object{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Isolate the two encoders with one reserved slot each and no network.
			c := &Client{environment: "test", release: "build.1", pending: make(chan envelope, 2), outstanding: 2}
			m := telemetry.Meta{Traceparent: parent[:54] + "1", RequestID: tc.requestID}
			c.encodeTransaction(tc.info, m, tc.spans, tc.ok, start, end)
			got := transactionFields(t, c)

			contexts := traceContext(m)
			trace := contexts["trace"].(object)
			trace["op"], trace["status"] = tc.info.op, status(tc.ok)
			event := object{
				"type": "transaction", "transaction": tc.info.name, "contexts": contexts,
				"spans": tc.spans, "start_timestamp": start, "timestamp": end,
			}
			if tc.info.method != "" {
				event["request"] = object{"method": tc.info.method}
				event["transaction_info"] = object{"source": "route"}
			}
			if tc.info.op == "operation" {
				event["tags"] = object{"request_id": m.RequestID}
			}
			c.encode("transaction", event)
			if want := transactionFields(t, c); !reflect.DeepEqual(got, want) {
				t.Fatalf("typed=%+v, generic=%+v", got, want)
			}
		})
	}
}

func TestSentryTransactionEncodingLimits(t *testing.T) {
	// A fixed timestamp and fixed-width UUID make the byte boundary exact.
	const limit = 256 << 10
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	encode := func(field any) *Client {
		c := &Client{pending: make(chan envelope, 1), outstanding: 1}
		m := telemetry.Meta{Traceparent: parent[:54] + "1"}
		info := transactionInfo{name: "orders", op: "operation"}
		c.encodeTransaction(info, m, []object{{"op": field}}, true, start, start)
		return c
	}
	size := func(field string) int {
		c := encode(field)
		if len(c.pending) != 1 {
			t.Fatal("valid payload rejected")
		}
		return len(bytes.Split((<-c.pending).body, []byte{'\n'})[2])
	}
	padding := strings.Repeat("x", limit-size(""))
	if size(padding) != limit {
		t.Fatal("wrong size at the payload limit")
	}
	for _, field := range []any{padding + "x", time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), make(chan int)} {
		c := encode(field)
		if c.outstanding != 0 || len(c.pending) != 0 || c.DropStats() != (DropStats{Encoding: 1}) {
			t.Fatalf("encoding failure leaked a slot or lost accounting: %+v", c.DropStats())
		}
	}
}
