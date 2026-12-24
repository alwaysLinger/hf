// Package acceptance_test exercises the same public APIs available to an application.
package acceptance_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"

	"github.com/huangdijia/hyperf-go/src/config"
	"github.com/huangdijia/hyperf-go/src/contextx"
	"github.com/huangdijia/hyperf-go/src/di"
	"github.com/huangdijia/hyperf-go/src/event"
	"github.com/huangdijia/hyperf-go/src/kernel"
	"github.com/huangdijia/hyperf-go/src/web"
)

// A monitored run has one constructor-owned worker with a pair of real
// descriptors. Microbenchmarks omit this instrumentation.
type monitor struct {
	entered                 chan struct{}
	resume                  chan struct{}
	active, calls, released atomic.Int64
	startError              error
	starts, stops           int
	reader, writer          *os.File
}

func (m *monitor) acquire(c *di.Container) error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	m.reader, m.writer = r, w
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, r)
		done <- errors.Join(err, r.Close())
	}()
	release := func() error {
		var early error
		if m.active.Load() != 0 {
			early = errors.New("released with live calls")
		}
		m.released.Add(1)
		return errors.Join(early, w.Close(), <-done)
	}
	if err := c.Own(release); err != nil {
		return errors.Join(err, release())
	}
	return nil
}

type orders struct{ m *monitor }

func (s *orders) echo(ctx context.Context, id string) (string, error) {
	if m := s.m; m != nil {
		m.active.Add(1)
		defer m.active.Add(-1)
		m.calls.Add(1)
		if id == "panic" {
			panic("internal cause")
		}
		if strings.HasPrefix(id, "hold-") {
			m.entered <- struct{}{}
			select {
			case <-m.resume:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		if m.released.Load() != 0 {
			return "", errors.New("service closed")
		}
	}
	if contextx.Has(ctx, "id") {
		return "", errors.New("inherited request value")
	}
	if err := contextx.Set(ctx, "id", id); err != nil {
		return "", err
	}
	return contextx.Get(ctx, "id", "").(string), ctx.Err()
}

func build(m *monitor, bootError error) (*kernel.App, error) {
	bus, err := event.NewNamed(nil)
	if err != nil {
		return nil, err
	}
	if bootError != nil {
		if err := bus.On(kernel.Boot, 0, func(context.Context, any) error { return bootError }); err != nil {
			return nil, err
		}
	}
	provider := func(r *di.Registry) error {
		return di.Provide(r, func(c *di.Container) (*orders, error) {
			if m != nil {
				if err := m.acquire(c); err != nil {
					return nil, err
				}
			}
			return &orders{m}, nil
		})
	}
	return kernel.Build(config.New(nil), bus, []di.Provider{provider}, func(a *kernel.App) error {
		s, err := di.Get[*orders](a.Container)
		if err != nil {
			return err
		}
		if m != nil {
			if err := a.Lifecycle.Append(kernel.Hook{
				Name:  "orders",
				Start: func(context.Context) error { m.starts++; return m.startError },
				Stop: func(context.Context) error {
					if m.active.Load() != 0 || m.released.Load() != 0 {
						return errors.New("stop must follow drain and precede DI cleanup")
					}
					m.stops++
					return nil
				},
			}); err != nil {
				return err
			}
		}
		a.Commands["order"] = func(ctx context.Context, args []string) (string, error) {
			if len(args) != 1 {
				return "", errors.New("expected one order ID")
			}
			return s.echo(ctx, args[0])
		}
		a.Routes = []web.Route{{Method: "POST", Pattern: "/orders/{id}", Handle: func(r *http.Request) (web.Response, error) {
			id := r.PathValue("id")
			if value, ok := web.Inputs(r).Post("id"); !ok || value != id {
				return web.Text(422, "invalid id"), nil
			}
			result, err := s.echo(r.Context(), id)
			return web.Text(200, result), err
		}}}
		return nil
	})
}

func request(c *http.Client, base, id, body string, status int, want string) error {
	res, err := c.Post(base+"/orders/"+id, "application/json", strings.NewReader(body))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	got, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode != status || string(got) != want {
		return fmt.Errorf("order %q: got %d %q, want %d %q", id, res.StatusCode, got, status, want)
	}
	return nil
}

func post(c *http.Client, base, id string) error {
	return request(c, base, id, `{"id":"`+id+`"}`, 200, id)
}
