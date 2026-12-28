package sentry

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/hyperf/hyperf-go/src/telemetry"
)

// These fields follow the same allowlist as the generic envelope encoder.
// Child operations may vary. Keep their captured values and JSON validation.
type transactionPayload struct {
	Type        string    `json:"type"`
	Name        string    `json:"transaction"`
	Environment string    `json:"environment"`
	Release     string    `json:"release"`
	EventID     string    `json:"event_id"`
	Platform    string    `json:"platform"`
	Start       time.Time `json:"start_timestamp"`
	End         time.Time `json:"timestamp"`
	Spans       []object  `json:"spans"`
	Contexts    struct {
		Trace struct {
			Type    string `json:"type"`
			TraceID string `json:"trace_id"`
			SpanID  string `json:"span_id"`
			Op      string `json:"op"`
			Status  string `json:"status"`
		} `json:"trace"`
	} `json:"contexts"`
	Request struct {
		Method string `json:"method"`
	} `json:"request,omitzero"`
	Info struct {
		Source string `json:"source"`
	} `json:"transaction_info,omitzero"`
	Tags *transactionTags `json:"tags,omitempty"`
}

type transactionTags struct {
	RequestID string `json:"request_id"`
}

// encodeTransaction consumes a reservation. The caller has already validated
// the nonempty sampled traceparent and frozen the transaction's span list.
func (c *Client) encodeTransaction(info transactionInfo, m telemetry.Meta, spans []object, ok bool, start, end time.Time) {
	payload := transactionPayload{
		Type: "transaction", Name: info.name, Environment: c.environment, Release: c.release,
		EventID: uuid(), Platform: "go", Start: start, End: end, Spans: spans,
	}
	trace := &payload.Contexts.Trace
	trace.Type, trace.TraceID, trace.SpanID = "trace", m.Traceparent[3:35], m.Traceparent[36:52]
	trace.Op, trace.Status = info.op, status(ok)
	if info.method != "" {
		payload.Request.Method = info.method
		payload.Info.Source = "route"
	}
	if info.op == "operation" {
		payload.Tags = &transactionTags{RequestID: m.RequestID}
	}
	body, err := json.Marshal(&payload)
	if err != nil || len(body) > 256<<10 {
		c.complete(&c.drops.Encoding)
		return
	}
	header, err := json.Marshal(struct {
		EventID string    `json:"event_id"`
		SentAt  time.Time `json:"sent_at"`
	}{payload.EventID, time.Now().UTC()})
	if err != nil {
		c.complete(&c.drops.Encoding)
		return
	}
	// Only the decimal length varies in this item header. All strings go
	// through encoding/json. Include room for the length and line breaks.
	const item = `{"type":"transaction","content_type":"application/json","length":`
	raw := make([]byte, 0, len(header)+len(item)+len(body)+16)
	raw = append(raw, header...)
	raw = append(raw, '\n')
	raw = append(raw, item...)
	raw = strconv.AppendInt(raw, int64(len(body)), 10)
	raw = append(raw, '}', '\n')
	raw = append(raw, body...)
	c.pending <- envelope{body: append(raw, '\n')}
}
