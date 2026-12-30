package demo

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/kernel"
	"github.com/hyperf/hf/web"
)

type Store struct{ Name string }

//hyperf:provide
func NewStore() *Store { return &Store{"demo"} }

//hyperf:inject
type View struct {
	Store *Store `hf:"inject"`
}

//hyperf:route GET /demo/{id}
func Show(req *http.Request, view *View, store *Store) (web.Response, error) {
	if view.Store != store || store == nil {
		return web.Response{}, errors.New("injection identity")
	}
	return web.Text(200, store.Name+":"+req.PathValue("id")), nil
}

//hyperf:provide
func Layers() *web.GlobalMiddleware {
	layer := func(name string) web.Middleware {
		return func(next web.Handler) web.Handler {
			return func(r *http.Request) (web.Response, error) {
				res, err := next(r)
				if err == nil {
					res.Headers.Add("Layer", name)
				}
				return res, err
			}
		}
	}
	return &web.GlobalMiddleware{layer("outer"), layer("inner")}
}

//hyperf:event
type Ping struct{ Count int }

//hyperf:listen
func OnPing(_ context.Context, p *Ping) error {
	p.Count++
	return nil
}

//hyperf:command demo ping
func Send(ctx context.Context, _ []string, d *event.NamedDispatcher) (string, error) {
	p := &Ping{}
	err := kernel.Publish(ctx, d, p)
	return strconv.Itoa(p.Count), err
}
