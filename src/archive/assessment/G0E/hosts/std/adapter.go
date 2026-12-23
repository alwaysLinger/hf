package adapter

import (
	"context"
	"net/http"

	"g0e.local/core"
)

func Bind(a *core.App) http.Handler { return bind(a, nil) }

func bind(a *core.App, begin func(context.Context) (context.Context, func())) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/leads", core.HTTP(a.Submit))
	mux.HandleFunc("POST /v1/leads/retry", core.HTTP(a.Retry))
	if begin != nil {
		return observe(begin)(mux)
	}
	return mux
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
