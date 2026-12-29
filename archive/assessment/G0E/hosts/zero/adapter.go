package adapter

import (
	"context"
	"net/http"

	"g0e.local/core"
	"github.com/zeromicro/go-zero/rest/chain"
	"github.com/zeromicro/go-zero/rest/router"
)

func Bind(a *core.App) http.Handler { return bind(a, nil) }

func bind(a *core.App, begin func(context.Context) (context.Context, func())) http.Handler {
	r := router.NewRouter()
	if err := r.Handle(http.MethodPost, "/v1/leads", core.HTTP(a.Submit)); err != nil {
		panic(err)
	}
	if err := r.Handle(http.MethodPost, "/v1/leads/retry", core.HTTP(a.Retry)); err != nil {
		panic(err)
	}
	if begin != nil {
		return chain.New(observe(begin)).Then(r)
	}
	return r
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
