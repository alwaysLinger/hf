package adapter

import (
	"context"
	"net/http"

	"g0e.local/core"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

func Bind(a *core.App) http.Handler { return bind(a, nil) }

func bind(a *core.App, begin func(context.Context) (context.Context, func())) http.Handler {
	opts := []khttp.ServerOption{
		khttp.Timeout(0),
		khttp.StrictSlash(false),
		khttp.NotFoundHandler(nil),
		khttp.MethodNotAllowedHandler(nil),
	}
	if begin != nil {
		opts = append(opts, khttp.Filter(observe(begin)))
	}
	server := khttp.NewServer(opts...)
	api := server.Route("/v1")
	api.POST("/leads", handle(a.Submit))
	api.POST("/leads/retry", handle(a.Retry))
	return server
}

func handle(action core.Action) khttp.HandlerFunc {
	h := core.HTTP(action)
	return func(ctx khttp.Context) error {
		h(ctx.Response(), ctx.Request())
		return nil
	}
}

func observe(begin func(context.Context) (context.Context, func())) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, end := begin(r.Context())
			defer end()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
