package adapter

import (
	core "g0b.local/common"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

func New(store core.Store, observer core.Observer) core.App {
	svc := core.NewService(store, observer)
	server := khttp.NewServer(
		khttp.Timeout(0),
		khttp.StrictSlash(false),
		khttp.NotFoundHandler(nil),
		khttp.MethodNotAllowedHandler(nil),
	)
	api := server.Route("/v1")
	api.POST("/leads", handle(svc.Submit))
	api.POST("/leads/retry", handle(svc.Retry))
	return core.App{HTTP: server, Consume: svc.Submit}
}

func handle(action core.Action) khttp.HandlerFunc {
	h := core.HTTP(action)
	return func(ctx khttp.Context) error {
		h(ctx.Response(), ctx.Request())
		return nil
	}
}
