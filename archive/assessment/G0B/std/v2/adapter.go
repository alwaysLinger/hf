package adapter

import (
	core "g0b.local/common"
	"net/http"
)

func New(store core.Store, observer core.Observer) core.App {
	svc := core.NewService(store, observer)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/leads", core.HTTP(svc.Submit))
	mux.HandleFunc("POST /v1/leads/retry", core.HTTP(svc.Retry))
	return core.App{HTTP: mux, Consume: svc.Submit}
}
