package feature

import (
	"context"
	"errors"

	"g0b.local/common/core"
)

// WithRetry retries a busy store once, without delaying the caller.
func WithRetry(s core.Store) core.Store {
	return StoreFunc(func(ctx context.Context, op, id string) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		changed, err := s.Save(ctx, op, id)
		if !errors.Is(err, ErrBusy) {
			return changed, err
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		return s.Save(ctx, op, id)
	})
}
