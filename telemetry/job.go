package telemetry

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/hyperf/hf/internal/jobwire"
	"github.com/hyperf/hf/queue"
)

type jobPayload struct {
	Meta Meta            `json:"context"`
	Body json.RawMessage `json:"body"`
}

// Job uses the reserved hf.trace.v1. destination prefix. Call JobHandler
// before decoding the business payload to restore the original name.
// Delayed work inherits correlation, never the producer's request deadline.
func Job(ctx context.Context, id, name string, payload any) (queue.Message, error) {
	m := Current(ctx)
	if !m.Valid() {
		return queue.Message{}, errors.New("telemetry: invalid producer metadata")
	}
	m.DeadlineMS = 0
	data, e := json.Marshal(payload)
	if e != nil {
		return queue.Message{}, e
	}
	if jobwire.Name(name) != name {
		return queue.Message{}, queue.ErrInvalid
	}
	msg, err := queue.NewMessage(id, name, jobPayload{m, data})
	if err != nil {
		return queue.Message{}, err
	}
	msg.Name = jobwire.Prefix + name
	if err = msg.Validate(); err != nil {
		return queue.Message{}, err
	}
	return msg, nil
}

// JobHandler belongs inside the business handler, after a durable store
// has verified the original envelope. Its lifetime is the worker's context.
func (r *Recorder) JobHandler(h queue.Handler) queue.Handler {
	return func(ctx context.Context, m queue.Message) error {
		raw, body := jobwire.Split(m.Payload)
		var meta Meta
		if h == nil || raw == nil || json.Unmarshal(raw, &meta) != nil || !meta.Valid() || meta.DeadlineMS != 0 {
			return queue.Permanent(errors.New("telemetry: invalid traced job"))
		}
		m.Name = jobwire.Name(m.Name)
		if m.Name == "" || jobwire.Name(m.Name) != m.Name {
			return queue.Permanent(queue.ErrInvalid)
		}
		ctx, end := r.Begin(With(ctx, meta), "consumer", m.Name)
		status := "error"
		defer func() { end(status) }()
		m.Payload = body
		err := h(ctx, m)
		if err == nil {
			status = "ok"
		}
		return err
	}
}
