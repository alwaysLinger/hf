package di

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
)

var ErrLazyClosed = errors.New("di: lazy service closed")

// Lazy is an opt-in per-container service. The first call, including any
// initialization error, is memoized. The factory may not call its own Get.
// Acquisition of dependencies belongs to the synchronous boot phase.
type Lazy[T any] struct {
	mu                sync.Mutex
	factory           func() (T, func() error, error)
	value             T
	release           func() error
	initErr, closeErr error
	closed, started   bool
}

func NewLazy[T any](f func() (T, func() error, error)) *Lazy[T] { return &Lazy[T]{factory: f} }
func (l *Lazy[T]) Get() (T, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var zero T
	if l.closed {
		return zero, ErrLazyClosed
	}
	if f := l.factory; f != nil {
		l.factory = nil
		l.started = true
		l.value, l.release, l.initErr = acquire("lazy", f)
		if l.initErr != nil {
			l.value = zero
			if l.release != nil {
				l.initErr = errors.Join(l.initErr, runCleanup(l.release))
				l.release = nil
			}
		}
	} else if !l.started {
		return zero, errors.New("di: missing lazy factory")
	}
	return l.value, l.initErr
}

func isNil(x any) bool {
	v := reflect.ValueOf(x)
	if !v.IsValid() {
		return true
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan, reflect.Interface:
		return v.IsNil()
	}
	return false
}
func acquire[T any](kind string, f func() (T, func() error, error)) (v T, release func() error, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("di: %s constructor panic: %v", kind, p)
		}
	}()
	v, release, err = f()
	if err == nil && isNil(v) {
		err = fmt.Errorf("di: nil %s service", kind)
	}
	return
}

// Close is safe to call repeatedly after all users have drained.
func (l *Lazy[T]) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.closed {
		l.closed = true
		l.factory = nil
		if l.release != nil {
			l.closeErr = runCleanup(l.release)
			l.release = nil
		}
	}
	return l.closeErr
}
