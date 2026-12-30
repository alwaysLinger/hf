// Package dispatch demonstrates direct publication when retrying the same
// intent is safe. For atomic database changes see modules/app/outbox.go.
package dispatch

import (
	"context"
	"errors"
	"sync"

	"github.com/hyperf/hf/invocation"
	"github.com/hyperf/hf/queue"
)

const job = "title.index.v1"

var ErrRecursive = errors.New("a title job must not enqueue itself")

type Change struct {
	Title string `json:"title"`
}

// key identifies a single change, including its tenant, SKU and revision.
// Keep it stable if publication succeeds but the caller loses the reply.
func Submit(ctx context.Context, p queue.Publisher, key string, change Change) error {
	if current, ok := invocation.Current(ctx); ok && current.Kind == invocation.Job && current.Name == job {
		return ErrRecursive
	}
	msg, err := queue.NewMessage(key, job, change)
	if err != nil {
		return err
	}
	return p.Publish(ctx, msg)
}

// This example remembers results for the lifetime of one application only.
type Index struct {
	mu    sync.Mutex
	items map[string]Change
}

//hyperf:provide
func NewIndex() *Index { return &Index{items: make(map[string]Change)} }

func (idx *Index) Lookup(key string) (Change, bool) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	row, ok := idx.items[key]
	return row, ok
}

//hyperf:job title.index.v1
func Apply(ctx context.Context, key string, change Change, idx *Index) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if old, exists := idx.items[key]; exists {
		if old != change {
			return queue.Permanent(errors.New("conflicting change for this key"))
		}
		return nil
	}
	idx.items[key] = change
	return nil
}
