package adapter

import (
	core "g0b.local/common"
	"g0b.local/kit/bind"
)

func New(store core.Store, observer core.Observer) core.App {
	svc := core.NewService(store, observer)
	m := bind.New()
	m.Post("/v1/leads", svc.Submit)
	m.Post("/v1/leads/retry", svc.Retry)
	return core.App{HTTP: m, Consume: svc.Submit}
}
