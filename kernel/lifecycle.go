package kernel

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Hook registers one component. Start and Stop run synchronously. Stop must
// tolerate a partially completed Start. Use the Start context only for startup.
type Hook struct {
	Name  string
	Start func(context.Context) error
	Stop  func(context.Context) error
}

// Lifecycle is scoped to one App. Constructors and Boot listeners can append
// hooks. The list freezes before the first Start. Never copy after first use.
type Lifecycle struct {
	mu      sync.Mutex
	hooks   []Hook
	sealed  bool
	started int
}

// Append adds a unique named hook. Only the kernel starts and stops hooks.
func (l *Lifecycle) Append(h Hook) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sealed {
		return errors.New("kernel: lifecycle already sealed")
	}
	if strings.TrimSpace(h.Name) == "" || h.Start == nil && h.Stop == nil {
		return errors.New("kernel: hook needs a name and a callback")
	}
	for _, existing := range l.hooks {
		if existing.Name == h.Name {
			return fmt.Errorf("kernel: duplicate hook %q", h.Name)
		}
	}
	l.hooks = append(l.hooks, h)
	return nil
}

func (l *Lifecycle) seal() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sealed = true
}

func (l *Lifecycle) start(ctx context.Context) error {
	l.seal()
	for i, h := range l.hooks {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Arm rollback before Start, including when it panics.
		l.started = i + 1
		if h.Start != nil {
			if err := h.Start(ctx); err != nil {
				return fmt.Errorf("start %q: %w", h.Name, err)
			}
		}
	}
	return ctx.Err()
}

func (l *Lifecycle) stop(ctx context.Context) error {
	l.seal()
	var result error
	for i := l.started - 1; i >= 0; i-- {
		h := l.hooks[i]
		if h.Stop == nil {
			continue
		}
		if err := stopHook(ctx, h.Stop); err != nil {
			result = errors.Join(result, fmt.Errorf("stop %q: %w", h.Name, err))
		}
	}
	return errors.Join(result, ctx.Err())
}

func stopHook(ctx context.Context, f func(context.Context) error) (err error) {
	defer func() {
		if v := recover(); v != nil {
			if e, ok := v.(error); ok {
				err = fmt.Errorf("panic: %w", e)
			} else {
				err = fmt.Errorf("panic: %v", v)
			}
		}
	}()
	return f(ctx)
}
