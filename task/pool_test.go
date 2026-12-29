package task

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
)

func TestLateCompletion(t *testing.T) {
	ctx := context.Background()
	p, _ := New(1)
	release := make(chan struct{})
	fn := func(context.Context) (int, error) { <-release; return 42, nil }
	f, e := Submit(ctx, p, fn)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Submit(ctx, p, fn); !errors.Is(e, ErrBusy) {
		t.Fatal(e)
	}
	short, cancel := context.WithTimeout(ctx, time.Millisecond)
	defer cancel()
	if _, e = f.Wait(short); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
	if e = p.Shutdown(short); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
	if _, e = Submit(ctx, p, fn); !errors.Is(e, ErrClosed) {
		t.Fatal(e)
	}
	close(release)
	for range 2 {
		if v, e := f.Wait(ctx); e != nil || v != 42 {
			t.Fatal(v, e)
		}
		if e = p.Shutdown(ctx); e != nil {
			t.Fatal(e)
		}
	}
}
func TestPanicAndCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	p, _ := New(1)
	f, _ := Submit(ctx, p, func(context.Context) (int, error) { panic("x") })
	if _, e := f.Wait(ctx); e == nil {
		t.Fatal("panic lost")
	}
	f, _ = Submit(ctx, p, func(c context.Context) (int, error) { <-c.Done(); return 0, c.Err() })
	cancel()
	if _, e := f.Wait(context.Background()); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if e := p.Shutdown(context.Background()); e != nil {
		t.Fatal(e)
	}
}
func TestGoexit(t *testing.T) {
	p, _ := New(1)
	f, err := Submit(t.Context(), p, func(context.Context) (int, error) { runtime.Goexit(); return 0, nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Wait(t.Context()); err == nil {
		t.Fatal("unexpected success")
	}
}
