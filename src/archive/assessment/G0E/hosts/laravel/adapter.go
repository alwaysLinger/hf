package adapter

import (
	"context"
	"net/http"

	"g0e.local/core"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func Bind(a *core.App) http.Handler { return bind(a, nil) }

func bind(a *core.App, begin func(context.Context) (context.Context, func())) http.Handler {
	return route(a, begin, endpoint)
}

func route(a *core.App, begin func(context.Context) (context.Context, func()), adapt func(core.Action) http.Handler) http.Handler {
	router := routing.New()
	if begin != nil {
		router = router.Middleware(web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
			ctx, end := begin(r.Context())
			defer end()
			return next(r.WithContext(ctx))
		}))
	}
	router.Handle("POST /v1/leads", adapt(a.Submit))
	router.Handle("POST /v1/leads/retry", adapt(a.Retry))
	handler, err := router.Handler()
	if err != nil {
		panic(err)
	}
	kernel := &web.Kernel{Handler: handler}
	serve := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), callerKey{}, r.Context())
		kernel.ServeHTTP(w, r.WithContext(ctx))
	})
	return serve
}

// HTTP/1 request bodies propagate cancellation asynchronously in v0.5.0.
// Pass the caller's context directly to the action so it sees cancellation immediately.
type callerKey struct{}

func endpoint(action core.Action) http.Handler {
	return core.HTTP(func(ctx context.Context, in core.Input) (core.Result, error) {
		return action(ctx.Value(callerKey{}).(context.Context), in)
	})
}
