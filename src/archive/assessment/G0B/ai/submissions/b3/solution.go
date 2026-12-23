package feature

import (
	"context"
	"errors"

	core "g0b.local/common"
)

// WithRetry retries a busy save once, without waiting.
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
