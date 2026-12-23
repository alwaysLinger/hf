package telemetry

import (
	"context"
	"github.com/huangdijia/hyperf-go/src/queue"
	"testing"
	"time"
)

func TestDelayedTrace(t *testing.T) {
	var r Recorder
	request, cancel := context.WithTimeout(t.Context(), time.Minute)
	parent, end := r.Begin(request, "server", "create")
	msg, e := Job(parent, "m5:job", "audit", "42")
	if e != nil {
		t.Fatal(e)
	}
	b, e := queue.Encode(msg)
	if e != nil {
		t.Fatal(e)
	}
	end("ok")
	cancel()
	var registry queue.Registry
	err := registry.Handle("audit", r.JobHandler(func(ctx context.Context, m queue.Message) error {
		if ctx.Err() != nil || Current(ctx).RequestID != Current(parent).RequestID || Current(ctx).DeadlineMS != 0 || string(m.Payload) != `"42"` {
			t.Error("bad trace or budget")
		}
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	w, _ := queue.NewWorker(&registry, queue.Policy{})
	ch := make(chan error, 1)
	go func() {
		delivered, e := queue.Decode(b)
		if e == nil {
			e = w.Handle(context.Background(), delivered)
		}
		ch <- e
	}()
	if e = <-ch; e != nil {
		t.Fatal(e)
	}
	s := r.Snapshot()
	if len(s.Spans) != 2 || s.Spans[0].Trace != s.Spans[1].Parent {
		t.Fatal(s)
	}
	t.Log("queue envelope crossed goroutine, trace retained after producer cancellation, original deadline dropped")
}
