package telemetry_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/hyperf/hf/invocation"
	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/telemetry"
)

func TestTracedJobDestination(t *testing.T) {
	type change struct {
		Title string `json:"title"`
	}
	ctx := t.Context()
	const job = "index"
	rec := telemetry.NewRecorder()
	traced, err := telemetry.Job(ctx, "A", job, change{"tea"})
	if err != nil || traced.Name != "hf.trace.v1.index" {
		t.Fatal(traced.Name, err)
	}
	if _, err = telemetry.Job(ctx, "A", traced.Name, nil); !errors.Is(err, queue.ErrInvalid) {
		t.Fatal("nested destination", err)
	}
	if _, err = telemetry.Job(ctx, "A", strings.Repeat("i", 255), nil); !errors.Is(err, queue.ErrInvalid) {
		t.Fatal("oversized destination", err)
	}
	var registry queue.Registry
	calls := 0
	err = queue.Register(&registry, job, func(c context.Context, id string, in change) error {
		calls++
		info, ok := invocation.Current(c)
		if id != "A" || in.Title != "tea" || !ok || info.Name != job {
			t.Fatalf("job %s scope %+v input %+v", id, info, in)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Handle(traced.Name, func(context.Context, queue.Message) error { return nil }); err == nil {
		t.Fatal("reserved name registered")
	}
	w, err := queue.NewWorker(&registry, queue.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	var legacy queue.Message
	if err = json.Unmarshal([]byte(`{"id":"A","name":"index","payload":{"context":{},"body":{"title":"tea"}}}`), &legacy); err != nil {
		t.Fatal(err)
	}
	for _, m := range []queue.Message{traced, legacy} {
		before := calls
		if !queue.IsPermanent(w.Handle(ctx, m)) || calls != before {
			t.Fatal("envelope reached plain decoder")
		}
		if err = queue.RunAttempt(ctx, m, rec.JobHandler(w.Handle)); err != nil || calls != before+1 {
			t.Fatal("trace delivery", err, calls)
		}
	}
	for _, payload := range []string{`{"title":"tea","body":{"revision":1}}`, `{"title":"tea","context":{},"body":{}}`} {
		m, err := queue.NewMessage("A", job, json.RawMessage(payload))
		if err != nil {
			t.Fatal(err)
		}
		before := calls
		if err = w.Handle(ctx, m); err != nil || calls != before+1 {
			t.Fatal("extension fields rejected", err)
		}
		if !queue.IsPermanent(rec.JobHandler(w.Handle)(ctx, m)) || calls != before+1 {
			t.Fatal("plain job treated as trace")
		}
	}
}
