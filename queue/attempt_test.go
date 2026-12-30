package queue_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hyperf/hf/di"
	"github.com/hyperf/hf/queue"
)

func TestWorkerDeliveryDecision(t *testing.T) {
	ctx, m := t.Context(), message(t)
	temporary := errors.New("temporary")
	calls, releases := 0, 0
	svc := di.NewScoped(func(context.Context) (int, func() error, error) {
		return 1, func() error { releases++; return queue.ErrPermanent }, nil
	})
	var registry queue.Registry
	if err := registry.Handle(m.Name, func(ctx context.Context, _ queue.Message) error {
		if _, err := svc.Get(ctx); err != nil {
			return err
		}
		calls++
		return temporary
	}); err != nil {
		t.Fatal(err)
	}
	once, err := queue.NewWorker(&registry, queue.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	err = once.Handle(ctx, m)
	// Both errors remain discoverable, but the release did not reject this job.
	if !errors.Is(err, temporary) || !errors.Is(err, queue.ErrPermanent) || queue.IsPermanent(fmt.Errorf("wrapped: %w", err)) {
		t.Fatal(err)
	}
	for _, decision := range []error{queue.ErrPermanent, queue.Permanent(temporary)} {
		for _, joined := range []error{errors.Join(err, decision), errors.Join(decision, err)} {
			if !queue.IsPermanent(fmt.Errorf("wrapped: %w", joined)) {
				t.Fatalf("lost explicit permanent decision: %v", joined)
			}
		}
	}
	parked := 0
	sink := errors.New("dead letter unavailable")
	w, err := queue.NewWorker(&registry, queue.Policy{Attempts: 2, DeadLetter: func(_ context.Context, f queue.Failure) error {
		parked++
		if !errors.Is(f.Cause, temporary) || errors.Is(f.Cause, queue.ErrPermanent) || f.Attempts != 2 {
			t.Errorf("sink received %+v", f)
		}
		return queue.Permanent(sink)
	}})
	if err != nil {
		t.Fatal(err)
	}
	err = w.Handle(ctx, m)
	if !errors.Is(err, sink) || !errors.Is(err, temporary) || queue.IsPermanent(err) || calls != 3 || releases != calls || parked != 1 {
		t.Fatalf("error=%v calls=%d releases=%d parked=%d", err, calls, releases, parked)
	}
}

func TestAttemptDelegation(t *testing.T) {
	m := message(t)
	starts, releases := 0, 0
	svc := di.NewScoped(func(context.Context) (int, func() error, error) {
		starts++
		return starts, func() error { releases++; return nil }, nil
	})
	worker := func(h queue.Handler) *queue.Worker {
		t.Helper()
		var r queue.Registry
		if err := r.Handle(m.Name, h); err != nil {
			t.Fatal(err)
		}
		w, err := queue.NewWorker(&r, queue.Policy{Attempts: 2})
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	child := worker(func(ctx context.Context, msg queue.Message) error {
		n, err := svc.Get(ctx)
		if err != nil || n == 1 {
			t.Fatalf("reused parent scope: %d %v", n, err)
		}
		if n%2 == 0 {
			return errors.New("retry in child scope")
		}
		return nil
	})
	parent := worker(func(ctx context.Context, msg queue.Message) error {
		if n, err := svc.Get(ctx); err != nil || n != 1 {
			t.Fatalf("lost scheduler scope: %d %v", n, err)
		}
		return child.Handle(ctx, msg) // Same envelope, new dispatch.
	})
	err := queue.RunAttempt(t.Context(), m, func(ctx context.Context, msg queue.Message) error {
		if _, err := svc.Get(ctx); err != nil {
			return err
		}
		other := msg
		other.Generation++
		if err := child.Handle(ctx, other); err != nil {
			return err
		}
		return parent.Handle(ctx, msg)
	})
	if err != nil || starts != 5 || releases != starts {
		t.Fatalf("error=%v starts=%d releases=%d", err, starts, releases)
	}
}
