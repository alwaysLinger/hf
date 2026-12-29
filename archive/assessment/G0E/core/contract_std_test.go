package core_test

import (
	core "g0e.local/core"
	"g0e.local/core/contract"
	"net/http"
	"testing"
)

func TestInMemory(t *testing.T) {
	contract.Run(t, func(a *core.App) http.Handler {
		mux := http.NewServeMux()
		mux.HandleFunc("POST /v1/leads", core.HTTP(a.Submit))
		mux.HandleFunc("POST /v1/leads/retry", core.HTTP(a.Retry))
		return mux
	})
}
