package kafka

import (
	"context"
	"errors"
	"sync"

	"github.com/hyperf/hyperf-go/src/queue"
	"github.com/twmb/franz-go/pkg/kgo"
)

// ErrRevoked marks work whose group assignment ended before commit.
var ErrRevoked = errors.New("kafka: delivery assignment revoked")

// Range assignment is eager: a rebalance revokes the entire assignment.
// There is only one record in flight, registered while Poll still blocks
// callbacks. Never hold the mutex across application code.
type deliveryFence struct {
	mu      sync.Mutex
	cancel  context.CancelCauseFunc
	revoked bool
}

func (f *deliveryFence) revoke(context.Context, *kgo.Client, map[string][]int32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cancel != nil {
		f.revoked = true
		f.cancel(ErrRevoked)
	}
}

func (f *deliveryFence) handle(ctx context.Context, m queue.Message, h queue.Handler, allow func(), commit func() error) error {
	work, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	f.mu.Lock()
	f.cancel = cancel
	f.revoked = false
	f.mu.Unlock()
	allow()
	err := work.Err()
	if err == nil {
		err = h(work, m)
	}
	// Serialize the bounded synchronous commit with the revoke callback.
	// The next assignment cannot reuse the result of this handler.
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancel = nil
	if f.revoked {
		return errors.Join(ErrRevoked, err)
	}
	if err != nil {
		return err
	}
	return commit()
}
