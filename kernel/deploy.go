package kernel

import (
	"context"
	"time"
)

// For HTTP only, stop admitting new work before closing the listener. The
// listener remains available to probes during endpoint removal. A failed
// listener may return early, so always join the timer goroutine.
func (a *App) delayedShutdown(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			return
		case <-parent.Done():
		}
		a.BeginDrain()
		timer := time.NewTimer(a.drainDelay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
			cancel()
		}
	}()
	return ctx, func() { cancel(); <-done }
}
