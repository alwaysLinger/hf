package queue_test

import (
	"context"
	"errors"
	"github.com/huangdijia/hyperf-go/src/queue"
	"testing"
	"time"
)

type job struct{ Order string }

func message(t *testing.T) queue.Message {
	t.Helper()
	m, e := queue.NewMessage("e1", "audit", job{"9007199254740993"})
	if e != nil {
		t.Fatal(e)
	}
	return m
}
func TestContract(t *testing.T) {
	m := message(t)
	b, err := queue.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	n, err := queue.Decode(b)
	if err != nil || n.Name != m.Name || n.ID != m.ID || string(m.Payload) != string(n.Payload) {
		t.Fatal(n, err)
	}
	for _, s := range []string{`{}`, `{"id":"x","name":"a","payload":1,"ID":"y"}`, `{"id":"x","name":"a","payload":1,"id":"y"}`, `{"id":"x","name":"a","payload":1,"generation":null}`, `{"id":"x","name":"a","payload":1,"generation":3,"generation":4}`, string(b) + "{}"} {
		if _, e := queue.Decode([]byte(s)); !errors.Is(e, queue.ErrInvalid) {
			t.Fatalf("accepted %s (%v)", s, e)
		}
	}
}
func TestRetryAndDeadLetter(t *testing.T) {
	var r queue.Registry
	n := 0
	fn := func(ctx context.Context, id string, v job) error {
		if id != "e1" || v.Order != "9007199254740993" {
			t.Fatal(id, v)
		}
		n++
		if n == 1 {
			panic("controlled")
		}
		if n < 3 {
			return errors.New("transient")
		}
		return nil
	}
	if queue.Register(&r, "audit", fn) != nil || queue.Register(&r, "audit", fn) == nil {
		t.Fatal("registration")
	}
	var failures []queue.Failure
	w, e := queue.NewWorker(&r, queue.Policy{Attempts: 3, DeadLetter: func(_ context.Context, f queue.Failure) error { failures = append(failures, f); return nil }})
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	m := message(t)
	if err := w.Handle(ctx, m); err != nil || n != 3 || len(failures) > 0 {
		t.Fatal(err, n)
	}
	m.Payload = []byte("123")
	if err := w.Handle(ctx, m); err != nil || len(failures) != 1 || failures[0].Attempts != 1 {
		t.Fatal(err, failures)
	}
	m.Name = "missing"
	if err := w.Handle(ctx, m); err != nil || len(failures) != 2 || failures[1].Attempts != 0 {
		t.Fatal(err)
	}
}
func TestDoNotAckOnFailure(t *testing.T) {
	var r queue.Registry
	sink := errors.New("sink offline")
	w, _ := queue.NewWorker(&r, queue.Policy{Timeout: time.Millisecond, DeadLetter: func(ctx context.Context, f queue.Failure) error { return sink }})
	m := message(t)
	if !errors.Is(w.Handle(context.Background(), m), sink) {
		t.Fatal("ack on dead letter failure")
	}
	r.Handle("audit", func(ctx context.Context, _ queue.Message) error { <-ctx.Done(); return ctx.Err() })
	if !errors.Is(w.Handle(context.Background(), m), context.DeadlineExceeded) {
		t.Fatal("lost error")
	}
	c, cancel := context.WithCancel(context.Background())
	cancel()
	if err := w.Handle(c, m); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, e := queue.NewWorker(&r, queue.Policy{Attempts: -1}); e == nil {
		t.Fatal("invalid policy")
	}
}
func TestPanickingSink(t *testing.T) {
	var r queue.Registry
	w, _ := queue.NewWorker(&r, queue.Policy{DeadLetter: func(context.Context, queue.Failure) error { panic("sink") }})
	if w.Handle(t.Context(), message(t)) == nil {
		t.Fatal("ack after panic")
	}
}
