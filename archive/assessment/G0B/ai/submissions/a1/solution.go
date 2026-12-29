package feature

import (
	"net/http"

	core "g0b.local/common"
)

func New(s core.Store, o core.Observer) core.App {
	service := core.NewService(s, o)
	mux := http.NewServeMux()
	post(mux, "/v1/leads", service.Submit)
	post(mux, "/v1/leads/retry", service.Retry)

	return core.App{
		HTTP:    mux,
		Consume: service.Submit,
	}
}
