package adapter

import (
	"context"
	"net/http"

	"g0e.local/core"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/util/guid"
)

func Bind(a *core.App) http.Handler { return bind(a, nil) }

func bind(a *core.App, begin func(context.Context) (context.Context, func())) http.Handler {
	s := ghttp.GetServer(guid.S())
	if begin != nil {
		s.Use(func(r *ghttp.Request) {
			ctx, end := begin(r.Context())
			defer end()
			r.SetCtx(ctx)
			r.Middleware.Next()
		})
	}
	s.BindHandler("POST:/v1/leads", ghttp.WrapF(core.HTTP(a.Submit)))
	s.BindHandler("POST:/v1/leads/retry", ghttp.WrapF(core.HTTP(a.Retry)))
	s.SetAddr("127.0.0.1:0")
	s.SetDumpRouterMap(false)
	if err := s.Start(); err != nil {
		panic(err)
	}
	return s
}
