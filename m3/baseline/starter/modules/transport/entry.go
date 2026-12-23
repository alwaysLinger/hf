package transport

import (
	"context"
	"encoding/json"
	"errors"
	"example.org/hyperf-go/web"
	"example.org/orders/modules/orders"
	"net/http"
)

func checkout(ctx context.Context, s *orders.Service, id string) (string, error) {
	e, err := s.Checkout(ctx, id)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(e)
	return string(b), err
}

//hyperf:route GET /orders/{id}
func Get(r *http.Request, s *orders.Service) (web.Response, error) {
	b, err := checkout(r.Context(), s, r.PathValue("id"))
	if err != nil {
		return web.Text(422, err.Error()), nil
	}
	out := web.Text(200, b)
	out.Headers.Set("Content-Type", "application/json")
	return out, nil
}

//hyperf:command order
func Order(ctx context.Context, args []string, s *orders.Service) (string, error) {
	if len(args) != 1 {
		return "", errors.New("usage: order ID")
	}
	return checkout(ctx, s, args[0])
}
