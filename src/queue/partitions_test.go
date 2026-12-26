package queue

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// Hold one complete delivery open. An unrelated partition must still be able
// to publish, commit and acknowledge, while the original key cannot re-enter.
func TestPartitionProgress(t *testing.T) {
	p, err := NewPartitions(8)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	entered, release, done := make(chan int, 1), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- p.Do(ctx, "invoice-1", func(index int) error {
			entered <- index
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	var first int
	select {
	case first = <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := p.Do(ctx, "invoice-2", func(index int) error {
		if first == index || index < 0 || index >= 8 {
			t.Error("wrong partition")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// invoice-9 collides with invoice-1 at this count.
	for _, key := range []string{"invoice-1", "invoice-9"} {
		wait, stop := context.WithTimeout(ctx, 20*time.Millisecond)
		err := p.Do(wait, key, func(int) error { t.Fatal("entered busy partition"); return nil })
		stop()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(key, err)
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	other, _ := NewPartitions(8)
	for _, group := range []*Partitions{p, other} {
		if err := group.Do(ctx, "invoice-1", func(i int) error {
			if i != first || i != 2 {
				t.Errorf("unstable mapping: %d", i)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPartitionRelease(t *testing.T) {
	for _, n := range []int{-1, 0, 65537} {
		if _, err := NewPartitions(n); err == nil {
			t.Fatal(n)
		}
	}
	p, err := NewPartitions(1)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	called := atomic.Int32{}
	fn := func(int) error { called.Add(1); return nil }
	if p.Do(ctx, "", fn) == nil || p.Do(ctx, "key", nil) == nil || new(Partitions).Do(ctx, "key", fn) == nil {
		t.Fatal("invalid input accepted")
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if err := p.Do(canceled, "key", fn); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	failure := errors.New("unknown commit")
	if err := p.Do(ctx, "key", func(int) error { called.Add(1); return failure }); err != failure {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recover() != failure {
				t.Fatal("lost panic")
			}
		}()
		_ = p.Do(ctx, "key", func(int) error { panic(failure) })
	}()
	if err := p.Do(ctx, "next", fn); err != nil || called.Load() != 2 {
		t.Fatal(err, called.Load())
	}
}
