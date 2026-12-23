package engine

import (
	"context"
	"testing"
)

type pausedQueueSink struct {
	Sink
	entered chan<- Event
	resume  <-chan struct{}
}

func (s pausedQueueSink) Deliver(ctx context.Context, event Event) error {
	select {
	case s.entered <- event:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-s.resume:
		return s.Sink.Deliver(ctx, event)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestQueueSlowDeliveryTakeover(t *testing.T) {
	ctx, next := queueTest(t)
	seedQueue(t, ctx, next.Store, "slow")
	first := queueWorker(t, ctx)
	defer first.Store.Close()
	slowCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	entered := make(chan Event)
	resume := make(chan struct{})
	first.Sink = pausedQueueSink{first.Sink, entered, resume}
	type result struct {
		handled bool
		err     error
	}
	finished := make(chan result, 1)
	go func() {
		handled, err := first.Once(slowCtx)
		finished <- result{handled, err}
	}()

	var event Event
	select {
	case event = <-entered:
	case r := <-finished:
		t.Fatalf("first worker exited before delivery: handled=%v err=%v", r.handled, r.err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	s := next.Store
	checkQueueEvent(t, ctx, s, event.Seq, 1, false, 0)
	if ok, err := next.Once(ctx); err != nil || ok {
		t.Fatalf("unexpected takeover before expiry: handled=%v err=%v", ok, err)
	}

	// Expire only the blocked attempt, using the database clock.
	r, err := s.DB.ExecContext(ctx, `UPDATE hgc_events SET until_at=NOW(6)
		WHERE ns=? AND seq=? AND attempts=1 AND done=0 AND until_at>NOW(6)`, s.NS, event.Seq)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("expire first lease: rows=%d err=%v", n, err)
	}
	if ok, err := next.Once(ctx); err != nil || !ok {
		t.Fatalf("takeover: handled=%v err=%v", ok, err)
	}
	checkQueueEvent(t, ctx, s, event.Seq, 2, true, 1)

	close(resume)
	select {
	case late := <-finished:
		if !late.handled || late.err == nil || late.err.Error() != "stale lease" {
			t.Fatalf("late ack: handled=%v err=%v", late.handled, late.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkQueueEvent(t, ctx, s, event.Seq, 2, true, 1)
}
