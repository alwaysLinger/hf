package adapter

import (
	"context"
	"net/http"

	core "g0b.local/common"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func New(store core.Store, observer core.Observer) core.App {
	svc := core.NewService(store, observer)
	router := routing.New()
	router.Handle("POST /v1/leads", endpoint(svc.Submit))
	router.Handle("POST /v1/leads/retry", endpoint(svc.Retry))
	handler, err := router.Handler()
	if err != nil {
		panic(err)
	}
	kernel := &web.Kernel{Handler: handler}
	serve := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), callerKey{}, r.Context())
		kernel.ServeHTTP(w, r.WithContext(ctx))
	})
	return core.App{HTTP: serve, Consume: svc.Submit}
}

// HTTP/1 request bodies propagate cancellation asynchronously in v0.5.0.
// Pass the caller's context directly to the action so it sees cancellation immediately.
type callerKey struct{}

func endpoint(action core.Action) http.Handler {
	return core.HTTP(func(ctx context.Context, in core.Input) (core.Result, error) {
		return action(ctx.Value(callerKey{}).(context.Context), in)
	})
}
