package invocation

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/huangdijia/hyperf-go/src/contextx"
	"github.com/huangdijia/hyperf-go/src/di"
)

// Parallel executes tasks with at most limit independent DI scopes open.
// Each receives the same invocation metadata and a private shallow copy of
// selected contextx keys taken at submission. No keys are copied by default.
// The first failure cancels further work. All started tasks and cleanups
// finish before return. Results follow input order or are nil on error.
// Tasks must honor cancellation and must not return resources owned by a scope.
func Parallel[T any](parent context.Context, limit int, keys []string, tasks ...func(context.Context) (T, error)) ([]T, error) {
	if parent == nil || limit < 1 {
		return nil, errors.New("invocation: missing parent or invalid parallelism")
	}
	for i, task := range tasks {
		if task == nil {
			return nil, fmt.Errorf("invocation: missing task %d", i)
		}
	}
	ctx, cancel := context.WithCancel(contextx.Fork(parent, keys...))
	defer cancel()
	var cursor atomic.Int64
	values := make([]T, len(tasks))
	failures := make([]error, len(tasks))
	var wg sync.WaitGroup
	for range min(limit, len(tasks)) {
		wg.Go(func() {
			for ctx.Err() == nil {
				i := int(cursor.Add(1) - 1)
				if i >= len(tasks) {
					return
				}
				// Deferred completion also covers runtime.Goexit, which is not a panic.
				func() {
					completed := false
					child := contextx.New(ctx)
					_ = contextx.Copy(child, ctx)
					child, scope := di.WithScope(child)
					defer func() {
						if recover() != nil {
							failures[i] = errors.New("task panicked")
						} else if !completed {
							failures[i] = errors.New("task exited")
						}
						if failures[i] != nil {
							cancel()
						}
						failures[i] = errors.Join(failures[i], scope.Close())
						if failures[i] != nil {
							cancel()
							failures[i] = fmt.Errorf("invocation: task %d: %w", i, failures[i])
						}
					}()
					if child.Err() == nil {
						values[i], failures[i] = tasks[i](child)
					}
					completed = true
				}()
			}
		})
	}
	wg.Wait()
	if err := errors.Join(parent.Err(), errors.Join(failures...)); err != nil {
		return nil, err
	}
	return values, nil
}
