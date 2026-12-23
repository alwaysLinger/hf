// Package kernel owns one immutable assembly for the HTTP and CLI entry points.
package kernel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"reflect"
	"syscall"
	"time"

	"github.com/huangdijia/hyperf-go/src/application"
	"github.com/huangdijia/hyperf-go/src/config"
	"github.com/huangdijia/hyperf-go/src/contextx"
	"github.com/huangdijia/hyperf-go/src/di"
	"github.com/huangdijia/hyperf-go/src/event"
	"github.com/huangdijia/hyperf-go/src/web"
)

type Command func(context.Context, []string) (string, error)
type App struct {
	Container *di.Container
	Config    *config.Repository
	Bus       *event.NamedDispatcher
	HTTP      http.Handler
	Commands  map[string]Command
	Routes    []web.Route
}

const Boot = "framework.BootApplication"

// Publish derives the same package-qualified key as the compiler. Only pointers
// to named concrete events belong to the generated subscription table.
func Publish(ctx context.Context, bus *event.NamedDispatcher, payload any) error {
	v := reflect.ValueOf(payload)
	if !v.IsValid() || v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return errors.New("event must be a non-nil pointer to a named struct")
	}
	t := v.Elem().Type()
	if t.PkgPath() == "" || t.Name() == "" {
		return errors.New("anonymous event")
	}
	return bus.Dispatch(ctx, t.PkgPath()+"."+t.Name(), payload)
}

func Build(cfg *config.Repository, bus *event.NamedDispatcher, services []di.Provider, bind func(*App) error) (out *App, err error) {
	if cfg == nil || bus == nil || bind == nil {
		return nil, errors.New("kernel: missing assembly inputs")
	}
	defaults := []di.Provider{
		func(r *di.Registry) error {
			return di.Provide(r, func(*di.Container) (*config.Repository, error) { return cfg, nil })
		},
		func(r *di.Registry) error {
			return di.Provide(r, func(*di.Container) (*event.NamedDispatcher, error) { return bus, nil })
		},
	}
	c, err := di.Build(append(defaults, services...)...)
	if err != nil {
		return nil, err
	}
	defer func() {
		if x := recover(); x != nil {
			_ = c.Close()
			panic(x)
		}
		if err != nil {
			err = errors.Join(err, c.Close())
		}
	}()
	a := &App{Container: c, Config: cfg, Bus: bus, Commands: map[string]Command{}}
	if err = bind(a); err != nil {
		return nil, err
	}
	if err = bus.Dispatch(context.Background(), Boot, a); err != nil {
		return nil, fmt.Errorf("boot: %w", err)
	}
	limit, ok := cfg.Get("http.max_json_bytes", 1<<20).(int)
	if !ok || limit <= 0 {
		return nil, errors.New("kernel: http.max_json_bytes must be a positive int")
	}
	a.HTTP, err = web.NewServer(web.Options{Events: bus, Routes: a.Routes, MaxJSONBytes: int64(limit)})
	if err != nil {
		return nil, err
	}
	return a, nil
}
func (a *App) Close() error { return a.Container.Close() }
func (a *App) Call(ctx context.Context, name string, args ...string) (string, error) {
	f, ok := a.Commands[name]
	if !ok {
		return "", fmt.Errorf("unknown command %q", name)
	}
	return f(contextx.New(ctx), args)
}

// Run takes ownership of a freshly created App. The process is responsible
// for displaying the returned error and selecting its exit code.
func Run(a *App, args []string) (err error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(args) > 0 && args[0] != "serve" {
		defer func() { err = errors.Join(err, a.Close()) }()
		result, err := a.Call(ctx, args[0], args[1:]...)
		if err == nil {
			fmt.Println(result)
		}
		return err
	}
	addr := "127.0.0.1:19503"
	if len(args) > 1 {
		addr = args[1]
	}
	if len(args) > 2 {
		return errors.Join(errors.New("usage: serve [address]"), a.Close())
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return errors.Join(err, a.Close())
	}
	fmt.Println("LISTEN", ln.Addr())
	return application.Serve(ctx, ln, a.HTTP, a.Close, 3*time.Second)
}
