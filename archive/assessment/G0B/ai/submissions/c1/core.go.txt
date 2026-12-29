package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

type Input struct {
	ID string `json:"id"`
}
type Result struct {
	ID        string `json:"id"`
	Changed   bool   `json:"changed"`
	Operation string `json:"operation"`
}
type Action func(context.Context, Input) (Result, error)
type App struct {
	HTTP    http.Handler
	Consume Action
}
type Store interface {
	Save(context.Context, string, string) (bool, error)
}
type Observer interface {
	Audit(context.Context, string, string, error)
	Changed(context.Context, Result)
}
type Service struct {
	store    Store
	observer Observer
}

func NewService(s Store, o Observer) *Service { return &Service{s, o} }
func (s *Service) Submit(ctx context.Context, in Input) (Result, error) {
	return s.execute(ctx, "submit", in)
}
func (s *Service) Retry(ctx context.Context, in Input) (Result, error) {
	return s.execute(ctx, "retry", in)
}

var ErrInvalid = errors.New("id required")

func (s *Service) execute(ctx context.Context, op string, in Input) (out Result, err error) {
	defer func() { s.observer.Audit(ctx, op, in.ID, err) }()
	if err = ctx.Err(); err != nil {
		return
	}
	if in.ID == "" {
		return Result{}, ErrInvalid
	}
	changed, err := s.store.Save(ctx, op, in.ID)
	if err != nil {
		return Result{}, err
	}
	out = Result{in.ID, changed, op}
	if changed {
		s.observer.Changed(ctx, out)
	}
	return
}
func HTTP(f Action) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in Input
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "invalid JSON", 400)
			return
		}
		out, err := f(r.Context(), in)
		switch {
		case errors.Is(err, ErrInvalid):
			http.Error(w, err.Error(), 422)
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			http.Error(w, "timeout", 504)
		case err != nil:
			http.Error(w, "save failed", 503)
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(out)
		}
	}
}
