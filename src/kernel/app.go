// Package kernel owns one immutable assembly for the HTTP and CLI entry points.
package kernel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"reflect"
	"sync"
	"sync/atomic"
	"syscall"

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
	Lifecycle *Lifecycle

	runtime   config.Runtime
	closeOnce sync.Once
	closed    atomic.Bool
	closeErr  error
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

// Build assembles an app with an independent lifecycle.
func Build(cfg *config.Repository, bus *event.NamedDispatcher, services []di.Provider, bind func(*App) error) (out *App, err error) {
	return BuildContext(context.Background(), cfg, bus, services, bind)
}

// BuildContext validates configuration before acquiring dependencies, binds
// routes and listeners, dispatches Boot, then starts registered components.
// The startup context does not control the lifetime of a successful App.
func BuildContext(ctx context.Context, cfg *config.Repository, bus *event.NamedDispatcher, services []di.Provider, bind func(*App) error) (out *App, err error) {
	if ctx == nil || cfg == nil || bus == nil || bind == nil {
		return nil, errors.New("kernel: missing assembly inputs")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Snapshot overrides once. Boot listeners can still supply application
	// defaults but cannot override a deployment's explicit environment.
	env := map[string]string{}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	runtime, err := config.LoadRuntime(cfg, func(k string) (string, bool) {
		v, ok := os.LookupEnv(k)
		if ok {
			env[k] = v
		}
		return v, ok
	})
	if err != nil {
		return nil, err
	}
	apply := func(r config.Runtime) {
		cfg.Set("http.addr", r.HTTPAddr)
		cfg.Set("http.max_json_bytes", r.MaxJSONBytes)
		cfg.Set("shutdown.grace", r.ShutdownGrace)
	}
	apply(runtime)
	lc := &Lifecycle{}
	defaults := []di.Provider{
		func(r *di.Registry) error {
			return di.Provide(r, func(*di.Container) (*config.Repository, error) { return cfg, nil })
		},
		func(r *di.Registry) error {
			return di.Provide(r, func(*di.Container) (*event.NamedDispatcher, error) { return bus, nil })
		},
		func(r *di.Registry) error {
			return di.Provide(r, func(*di.Container) (*Lifecycle, error) { return lc, nil })
		},
	}
	c, err := di.Build(append(defaults, services...)...)
	if err != nil {
		lc.seal()
		return nil, err
	}
	a := &App{Container: c, Config: cfg, Bus: bus, Commands: map[string]Command{}, Lifecycle: lc, runtime: runtime}
	defer func() {
		if x := recover(); x != nil {
			_ = a.Close()
			panic(x)
		}
		if err != nil {
			err = errors.Join(err, a.Close())
		}
	}()
	if err = bind(a); err != nil {
		return nil, err
	}
	if err = bus.Dispatch(ctx, Boot, a); err != nil {
		return nil, fmt.Errorf("boot: %w", err)
	}
	runtime, err = config.LoadRuntime(cfg, lookup)
	if err != nil {
		return nil, err
	}
	a.runtime = runtime
	apply(runtime)
	opts := web.Options{Events: bus, Routes: a.Routes, MaxJSONBytes: int64(runtime.MaxJSONBytes)}
	// DI has already constructed all registered services. Existing applications
	// without the optional exception chain retain the standard text responses.
	if chain, lookupErr := di.Get[*web.ExceptionChain](c); lookupErr == nil {
		opts.Exceptions = *chain
	}
	if middleware, lookupErr := di.Get[*web.GlobalMiddleware](c); lookupErr == nil {
		opts.Global = *middleware
	}
	if router, lookupErr := di.Get[*web.Router](c); lookupErr == nil {
		opts, err = router.Mount(opts)
		if err != nil {
			return nil, err
		}
		a.Routes = opts.Routes
	}
	handler, err := web.NewServer(opts)
	if err != nil {
		return nil, err
	}
	// Wrap the whole HTTP lifecycle, including Received and Terminated.
	a.HTTP = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request, scope := di.WithScope(r.Context())
		defer func() {
			if closeErr := scope.Close(); closeErr != nil {
				// The response is already committed.
				log.Printf("kernel: HTTP scope cleanup: %v", closeErr)
			}
		}()
		handler.ServeHTTP(w, r.WithContext(request))
	})
	for name, command := range a.Commands {
		a.Commands[name] = func(ctx context.Context, args []string) (output string, err error) {
			ctx, scope := di.WithScope(ctx)
			defer func() {
				if closeErr := scope.Close(); closeErr != nil {
					err = errors.Join(err, closeErr)
				}
			}()
			return command(ctx, args)
		}
	}
	if err = lc.start(ctx); err != nil {
		return nil, err
	}
	return a, nil
}

// Runtime returns an immutable snapshot of the settings used at startup.
func (a *App) Runtime() config.Runtime { return a.runtime }

// Close runs stop hooks in reverse start order before releasing dependencies.
// Call it after all users have drained. Concurrent and repeated calls share
// one result. Hooks must not recursively close the application.
func (a *App) Close() error {
	a.closeOnce.Do(func() {
		a.closed.Store(true)
		if a.Lifecycle != nil {
			ctx, cancel := context.WithTimeout(context.Background(), a.runtime.ShutdownGrace)
			defer cancel()
			a.closeErr = a.Lifecycle.stop(ctx)
		}
		if a.Container != nil {
			a.closeErr = errors.Join(a.closeErr, a.Container.Close())
		}
	})
	return a.closeErr
}

func (a *App) Call(ctx context.Context, name string, args ...string) (string, error) {
	if a.closed.Load() {
		return "", errors.New("kernel: application closed")
	}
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
	return RunContext(ctx, a, args, os.Stdout)
}

// RunContext owns and closes a freshly built app. It does not install signal
// handlers. Cancel ctx to stop serving or notify a running command.
func RunContext(ctx context.Context, a *App, args []string, output io.Writer) (err error) {
	if a == nil {
		return errors.New("kernel: missing application")
	}
	defer func() { err = errors.Join(err, a.Close()) }()
	if ctx == nil || output == nil {
		return errors.New("kernel: missing context or output")
	}
	if a.closed.Load() {
		return errors.New("kernel: application closed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(args) > 0 && args[0] != "serve" {
		result, err := a.Call(ctx, args[0], args[1:]...)
		if err == nil {
			_, err = fmt.Fprintln(output, result)
		}
		return err
	}
	addr := a.runtime.HTTPAddr
	if len(args) > 2 {
		return errors.New("usage: serve [address]")
	}
	if len(args) > 1 {
		addr = args[1]
		if err := config.ValidateHTTPAddr(addr); err != nil {
			return err
		}
	}
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	handedOff := false
	defer func() {
		if !handedOff {
			err = errors.Join(err, ln.Close())
		}
	}()
	if _, err = fmt.Fprintln(output, "LISTEN", ln.Addr()); err != nil {
		return err
	}
	handedOff = true
	return application.Serve(ctx, ln, a.HTTP, nil, a.runtime.ShutdownGrace)
}
