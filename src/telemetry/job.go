package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/huangdijia/hyperf-go/src/queue"
)

type jobPayload struct {
	Meta Meta            `json:"context"`
	Body json.RawMessage `json:"body"`
}

// Job wraps the business payload only for consumers using JobHandler.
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
	return queue.NewMessage(id, name, jobPayload{m, data})
}

// JobHandler belongs inside the business handler, after a durable store
// has verified the original envelope. Its lifetime is the worker's context.
func (r *Recorder) JobHandler(h queue.Handler) queue.Handler {
	return func(ctx context.Context, m queue.Message) error {
		var payload jobPayload
		if h == nil || json.Unmarshal(m.Payload, &payload) != nil || len(payload.Body) == 0 || !payload.Meta.Valid() || payload.Meta.DeadlineMS != 0 {
			return queue.Permanent(errors.New("telemetry: invalid traced job"))
		}
		ctx, end := r.Begin(With(ctx, payload.Meta), "consumer", m.Name)
		status := "error"
		defer func() { end(status) }()
		m.Payload = payload.Body
		err := h(ctx, m)
		if err == nil {
			status = "ok"
		}
		return err
	}
}
