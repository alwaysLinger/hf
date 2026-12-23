package di

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func TestFirstAccess(t *testing.T) {
	var calls, closes atomic.Int32
	type store struct{ N int }
	l := NewLazy(func() (*store, func() error, error) {
		calls.Add(1)
		return &store{7}, func() error { closes.Add(1); return nil }, nil
	})
	if calls.Load() != 0 {
		t.Fatal("eager")
	}
	var wg sync.WaitGroup
	var out [128]*store
	for i := range out {
		wg.Go(func() {
			var err error
			out[i], err = l.Get()
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for _, x := range out {
		if x == nil || x != out[0] || x.N != 7 {
			t.Fatal("not shared")
		}
	}
	for range 24 {
		wg.Go(func() {
			if err := l.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 || closes.Load() != 1 {
		t.Fatal(calls.Load(), closes.Load())
	}
	if _, err := l.Get(); !errors.Is(err, ErrLazyClosed) {
		t.Error(err)
	}
}
func TestLazyErrorAndUnused(t *testing.T) {
	for _, mode := range []string{"panic", "fail", "nil", "unused"} {
		calls, closed := 0, 0
		l := NewLazy(func() (*int, func() error, error) {
			calls++
			if mode == "panic" {
				panic("failed")
			}
			var err error
			if mode == "fail" {
				err = errors.New("failed")
			}
			return nil, func() error { closed++; return nil }, err
		})
		if mode == "unused" {
			l.Close()
			if calls != 0 || closed != 0 {
				t.Fatal(mode)
			}
			continue
		}
		for range 3 {
			if _, e := l.Get(); e == nil {
				t.Fatal(mode)
			}
		}
		l.Close()
		if calls != 1 || (mode != "panic" && closed != 1) {
			t.Fatal(mode, calls, closed)
		}
	}
}
