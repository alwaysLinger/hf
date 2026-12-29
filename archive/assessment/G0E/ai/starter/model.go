// Package core demonstrates the same unit of work behind two transports.
package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
)

type Input struct {
	ID string `json:"id"`
}
type Result struct {
	ID        string `json:"id"`
	Operation string `json:"operation"`
	Changed   bool   `json:"changed"`
}
type Action func(context.Context, Input) (Result, error)
type App struct{ Submit, Retry, Consume Action }

type AuditKey struct{}
type Step struct{ Tag, Trace string }

// Env holds test observations; configuration is immutable once built.
type Env struct {
	Fail          string
	Stop          bool
	ObserverError bool
	mu            sync.Mutex
	log           []Step
}

func (e *Env) Note(ctx context.Context, s string) {
	id, _ := ctx.Value(AuditKey{}).(string)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.log = append(e.log, Step{s, id})
}
func (e *Env) Read() []Step { e.mu.Lock(); defer e.mu.Unlock(); return append([]Step{}, e.log...) }
func (e *Env) Reset()       { e.mu.Lock(); defer e.mu.Unlock(); e.log = nil }

var ErrInvalid = errors.New("invalid")
var ErrStore = errors.New("write failed")
var ErrObserver = errors.New("listener failed")
var ErrPanic = errors.New("service panic")
var ErrOpen = errors.New("initialization failed")

func HTTP(f Action) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in Input
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			http.Error(w, "malformed", 400)
			return
		}
		out, err := f(r.Context(), in)
		switch {
		case errors.Is(err, ErrInvalid):
			http.Error(w, "invalid", 422)
		case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
			http.Error(w, "timeout", 504)
		case errors.Is(err, ErrStore):
			http.Error(w, "store", 503)
		case errors.Is(err, ErrObserver):
			http.Error(w, "event", 502)
		case err != nil:
			http.Error(w, "internal", 500)
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(out)
		}
	}
}

type Store struct {
	env  *Env
	mu   sync.Mutex
	seen map[string]bool
}
type Listener func(context.Context, Result) (bool, error)
type Middleware func(Action) Action
type Bus struct{ Ordered []Listener }
type Service struct {
	Store *Store
	Bus   *Bus
}
type Journal struct{ env *Env }

func (b *Bus) Emit(c context.Context, v Result) error {
	for _, l := range b.Ordered {
		stop, err := l(c, v)
		if err != nil {
			return err
		}
		if stop {
			break
		}
	}
	return nil
}
func (s *Store) Save(c context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.Err() != nil {
		return false, c.Err()
	}
	s.env.Note(c, "save")
	if id == "fail" {
		return false, ErrStore
	}
	if id == "panic" {
		panic("store panic")
	}
	if s.seen[id] {
		return false, nil
	}
	s.seen[id] = true
	return true, nil
}
func (s *Service) action(op string) Action {
	return func(c context.Context, in Input) (Result, error) {
		changed, err := s.Store.Save(c, in.ID)
		if err != nil {
			return Result{}, err
		}
		out := Result{in.ID, op, changed}
		if changed {
			err = s.Bus.Emit(c, out)
		}
		return out, err
	}
}
func chain(a Action, m []Middleware) Action {
	for i := len(m) - 1; i >= 0; i-- {
		a = m[i](a)
	}
	return a
}

// Release is called in reverse acquisition order, at most once.
func Release(stack []func()) func() {
	return sync.OnceFunc(func() {
		for i := len(stack) - 1; i >= 0; i-- {
			stack[i]()
		}
	})
}
