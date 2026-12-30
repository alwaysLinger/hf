// Package admission routes a stock lookup and a reservation to one RPC service.
package admission

import (
	"errors"
	"net/http"
	"time"

	"github.com/hyperf/hf/governance"
	"github.com/hyperf/hf/rpc"
	"github.com/hyperf/hf/web"
)

type item struct {
	SKU string `json:"sku"`
}
type stock struct {
	Available int `json:"available"`
}

// NewClient takes a trusted RPC URL. Share one client across requests. Its
// timeout covers both attempts and the wait in Policy.DoWithBackoff.
//
//hyperf:ignore
func NewClient(endpoint string) (*rpc.Client, error) {
	breaker, err := governance.NewBreaker(2, 5*time.Second)
	if err != nil {
		return nil, err
	}
	return &rpc.Client{
		Next:    func() (string, error) { return endpoint, nil },
		Timeout: time.Second,
		Policy:  governance.Policy{Attempts: 2, Backoff: 50 * time.Millisecond, Breaker: breaker},
	}, nil
}

// Routes shares a small demonstration budget between reads and writes.
// Install once at startup. The authenticated subject owns the budget.
func Routes(auth web.Authenticator, client *rpc.Client) ([]web.Route, error) {
	if client == nil {
		return nil, errors.New("missing stock client")
	}
	limit, err := web.RateLimit(1, time.Minute, 2)
	if err != nil {
		return nil, err
	}
	call := func(method string, idempotent bool) web.Handler {
		return func(r *http.Request) (web.Response, error) {
			result, err := rpc.Invoke[item, stock](r.Context(), client, method, item{SKU: r.PathValue("sku")}, idempotent)
			if errors.Is(err, governance.ErrOpen) || errors.Is(err, rpc.HTTPError(503)) {
				return web.Response{}, &web.HTTPError{Status: 503, Message: "Stock service unavailable"}
			}
			if err != nil {
				return web.Response{}, err
			}
			return web.JSON(200, result)
		}
	}
	return web.Group("/stock", []web.Middleware{web.Bearer(auth), limit},
		web.Route{Method: "GET", Pattern: "/{sku}", Handle: call("/stock/lookup", true)},
		web.Route{Method: "POST", Pattern: "/{sku}", Handle: call("/stock/reserve", false)},
	), nil
}
