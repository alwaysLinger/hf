package di_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/di"
)

func TestM15Scope(t *testing.T) {
	var builds, releases atomic.Int32
	factory := func(context.Context) (*int, func() error, error) {
		builds.Add(1)
		return new(int), func() error { releases.Add(1); return nil }, nil
	}
	service := di.NewScoped(factory)
	if _, err := service.Get(t.Context()); !errors.Is(err, di.ErrNoScope) {
		t.Fatal(err)
	}
	ctx, owner := di.WithScope(t.Context())
	var all [64]*int
	var wg sync.WaitGroup
	for i := range all {
		wg.Go(func() {
			v, err := service.Get(ctx)
			if err != nil {
				t.Error(err)
			}
			all[i] = v
		})
	}
	wg.Wait()
	for _, v := range all {
		if v == nil || v != all[0] {
			t.Fatal("not shared")
		}
	}
	child, nested := di.WithScope(ctx)
	second, err := service.Get(child)
	if err != nil || second == all[0] {
		t.Fatal("shared across scopes", err)
	}
	other, err := di.NewScoped(factory).Get(child)
	if err != nil || other == second {
		t.Fatal("different factories collided", err)
	}
	if err := nested.Close(); err != nil || ctx.Err() != nil || releases.Load() != 2 {
		t.Fatal(err)
	}
	for range 16 {
		wg.Go(func() {
			if err := owner.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if _, err := service.Get(ctx); !errors.Is(err, di.ErrScopeClosed) || releases.Load() != 3 || builds.Load() != 3 {
		t.Fatal(err, releases.Load(), builds.Load())
	}
	t.Log("64 concurrent resolutions shared one instance; nested scopes and same-type factories isolated")
}

func TestM15ScopeCleanup(t *testing.T) {
	ctx, owner := di.WithScope(t.Context())
	var record string
	sentinel := errors.New("release failed")
	dep := di.NewScoped(func(context.Context) (int, func() error, error) {
		return 1, func() error { record += "a"; return sentinel }, nil
	})
	service := di.NewScoped(func(ctx context.Context) (int, func() error, error) {
		v, err := dep.Get(ctx)
		return v + 1, func() error {
			record += "b"
			if _, e := dep.Get(ctx); !errors.Is(e, di.ErrScopeClosed) {
				t.Error(e)
			}
			panic("cleanup")
		}, err
	})
	if v, err := service.Get(ctx); v != 2 || err != nil {
		t.Fatal(v, err)
	}
	for range 2 {
		if err := owner.Close(); !errors.Is(err, sentinel) || !strings.Contains(err.Error(), "panic") || record != "ba" {
			t.Fatal(record, err)
		}
	}
	t.Log("nested cleanup order b,a; cleanup panic and error retained once")
}

func TestM15ScopeFailure(t *testing.T) {
	ctx, owner := di.WithScope(t.Context())
	failure, undo := errors.New("failed"), errors.New("undo")
	var calls, cleanup int
	service := di.NewScoped(func(context.Context) (*int, func() error, error) {
		calls++
		return new(int), func() error { cleanup++; return undo }, failure
	})
	for range 2 {
		if v, err := service.Get(ctx); v != nil || !errors.Is(err, failure) || !errors.Is(err, undo) || cleanup != 1 {
			t.Fatal(v, err, cleanup)
		}
	}
	nilValue := di.NewScoped(func(context.Context) (*int, func() error, error) { return nil, nil, nil })
	crash := di.NewScoped(func(context.Context) (int, func() error, error) { panic("failed") })
	if _, err := nilValue.Get(ctx); err == nil {
		t.Fatal("accepted typed nil")
	}
	if _, err := crash.Get(ctx); err == nil || !strings.Contains(err.Error(), "panic") {
		t.Fatal(err)
	}
	if err := owner.Close(); err != nil || calls != 1 || cleanup != 1 {
		t.Fatal(calls, cleanup, err)
	}
}

func TestM15ScopeCycle(t *testing.T) {
	deadline, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ctx, owner := di.WithScope(deadline)
	defer owner.Close()
	var first, second *di.Scoped[int]
	var ready sync.WaitGroup
	ready.Add(2)
	getOther := func(next **di.Scoped[int]) *di.Scoped[int] {
		return di.NewScoped(func(ctx context.Context) (int, func() error, error) {
			ready.Done()
			ready.Wait()
			v, e := (*next).Get(ctx)
			return v, nil, e
		})
	}
	first = getOther(&second)
	second = getOther(&first)
	result := make(chan error, 2)
	for _, service := range []*di.Scoped[int]{first, second} {
		go func() { _, e := service.Get(ctx); result <- e }()
	}
	for range 2 {
		if err := <-result; !errors.Is(err, di.ErrScopeCycle) {
			t.Fatal(err)
		}
	}
	var loop *di.Scoped[int]
	loop = di.NewScoped(func(ctx context.Context) (int, func() error, error) { v, e := loop.Get(ctx); return v, nil, e })
	if _, err := loop.Get(ctx); !errors.Is(err, di.ErrScopeCycle) {
		t.Fatal(err)
	}
	t.Log("self-cycle and cross-goroutine constructor cycle rejected")
}

func TestM15ScopeCancellation(t *testing.T) {
	ctx, owner := di.WithScope(t.Context())
	started := make(chan struct{})
	released := make(chan struct{})
	f := di.NewScoped(func(ctx context.Context) (int, func() error, error) {
		close(started)
		<-ctx.Done()
		return 42, func() error { close(released); return nil }, nil
	})
	done := make(chan error, 1)
	go func() { _, err := f.Get(ctx); done <- err }()
	<-started
	waiter, cancel := context.WithTimeout(ctx, 5*time.Millisecond)
	defer cancel()
	if _, err := f.Get(waiter); !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Fatal(err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-released:
	default:
		t.Fatal("did not wait for cleanup")
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	t.Log("waiter timeout isolated; closing scope canceled in-flight acquisition and waited for rollback")
}
