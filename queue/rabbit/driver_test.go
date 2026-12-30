package rabbit_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/queue/rabbit"
)

func TestDriverHandle(t *testing.T) {
	handles := map[rabbit.Driver]bool{{}: true}
	if !handles[rabbit.Driver{}] {
		t.Fatal("zero driver values must compare equal")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, d := range []*rabbit.Driver{nil, {}} {
		if err := d.Publish(t.Context(), queue.Message{}); !errors.Is(err, queue.ErrClosed) {
			t.Fatalf("publish on uninitialized driver: %v", err)
		}
		if err := d.Consume(t.Context(), nil); !errors.Is(err, queue.ErrClosed) {
			t.Fatalf("consume on uninitialized driver: %v", err)
		}
		if err := d.Publish(canceled, queue.Message{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("publish ignored cancellation: %v", err)
		}
		if err := d.Consume(canceled, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("consume ignored cancellation: %v", err)
		}
		for range 2 {
			if err := d.Close(); err != nil {
				t.Fatalf("close uninitialized driver: %v", err)
			}
		}
	}
}
