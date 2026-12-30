package errutil

import (
	"context"
	"time"
)

// ContextErr also checks the deadline itself. When a timer or the propagation
// from a parent is delayed, a child's Err can still be nil at the deadline.
func ContextErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d, ok := ctx.Deadline(); ok && !time.Now().Before(d) {
		return context.DeadlineExceeded
	}
	return nil
}
