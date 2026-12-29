package adapter

import (
	"net/http"

	core "g0b.local/common"
	"github.com/zeromicro/go-zero/rest/router"
)

func New(store core.Store, observer core.Observer) core.App {
	svc := core.NewService(store, observer)
	r := router.NewRouter()
	if err := r.Handle(http.MethodPost, "/v1/leads", core.HTTP(svc.Submit)); err != nil {
		panic(err)
	}
	if err := r.Handle(http.MethodPost, "/v1/leads/retry", core.HTTP(svc.Retry)); err != nil {
		panic(err)
	}
	return core.App{HTTP: r, Consume: svc.Submit}
}
