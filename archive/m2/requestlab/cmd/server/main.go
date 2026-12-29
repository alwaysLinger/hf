// Command server is a loopback-only compatibility fixture for requestlab.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"example.org/hyperf-go/event"
	"example.org/hyperf-go/web"
)

type domain string

func (d domain) Error() string { return string(d) }

type recorder struct {
	mu  sync.Mutex
	out *json.Encoder
}

func (p *recorder) step(r *http.Request, label string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.out.Encode([2]string{r.Header.Get("X-Id"), label}); err != nil {
		log.Fatal(err)
	}
}

func (p *recorder) lifecycle(phase string) event.Listener {
	return func(_ context.Context, payload any) error {
		e := payload.(*web.RequestEvent)
		step := phase
		if e.Response != nil {
			state := "ok"
			if e.Err != nil {
				state = "error"
			}
			step = fmt.Sprintf("%s/%d/%s", phase, e.Response.Status, state)
		}
		p.step(e.Request, step)
		if phase == e.Request.Header.Get("X-Mode") {
			p.step(e.Request, "fail."+phase)
			return domain(phase)
		}
		return nil
	}
}

func (p *recorder) layer(name string) web.Middleware {
	return func(next web.Handler) web.Handler {
		return func(r *http.Request) (web.Response, error) {
			mode := r.Header.Get("X-Mode")
			p.step(r, name+".in")
			if mode == name+".in" {
				return web.Response{}, domain(mode)
			}
			if mode == "deny" && name == "tenant" {
				p.step(r, "deny")
				return web.Text(403, "denied"), nil
			}
			res, err := next(r)
			if err != nil {
				return web.Response{}, err
			}
			p.step(r, name+".out")
			if mode == name+".out" {
				return web.Response{}, domain(mode)
			}
			res.Headers.Add("X-Layer", name)
			return res, nil
		}
	}
}

func (p *recorder) trap(r *http.Request, err error) (web.Response, bool) {
	var typed domain
	if !errors.As(err, &typed) {
		return web.Response{}, false
	}
	p.step(r, "trap")
	if r.Header.Get("X-Mode") == "trap" {
		panic("second failure")
	}
	return web.Text(409, err.Error()), true
}

func (p *recorder) show(r *http.Request) (web.Response, error) {
	p.step(r, "show")
	if mode := r.Header.Get("X-Mode"); mode == "controller" || mode == "trap" {
		return web.Response{}, domain(mode)
	}
	get := func(key string) string {
		if value := r.PathValue(key); value != "" {
			return value
		}
		return "-"
	}
	return web.Text(200, r.Pattern+"|"+get("id")+"|"+get("name")), nil
}

func (p *recorder) explicit(r *http.Request) (web.Response, error) {
	p.step(r, "explicit")
	return web.Text(202, "hidden"), nil
}

func (p *recorder) body(r *http.Request) (web.Response, error) {
	p.step(r, "body")
	in := web.Inputs(r)
	key := r.Header.Get("X-Key")
	if key == "" {
		key = "v"
	}
	value := func(v any, ok bool) any {
		if !ok {
			return "-"
		}
		return v
	}
	v, has := in.Get(key)
	data, err := json.Marshal([]any{has, value(v, has), value(in.Query(key)), value(in.Post(key))})
	return web.Response{Status: 200, Headers: http.Header{"Content-Type": {"application/json"}}, Body: data}, err
}

func (p *recorder) app() (*web.App, error) {
	d := event.New()
	for key, phase := range map[string]string{web.Received: "received", web.Handled: "handled", web.Terminated: "terminated"} {
		if err := d.On(key, 0, p.lifecycle(phase)); err != nil {
			return nil, err
		}
	}
	edge := func(method, path string, h web.Handler) web.Route {
		return web.Route{Method: method, Pattern: path, Handle: h, Middleware: []web.Middleware{p.layer("endpoint")}}
	}
	v1 := web.Group("/v1", []web.Middleware{p.layer("version")},
		edge("GET", "/users/new", p.show),
		edge("HEAD", "/users/new", p.explicit),
		edge("GET", "/users/{id}", p.show),
		edge("POST", "/users/{id}", p.show),
		edge("GET", "/a/{id}/last", p.show),
		edge("GET", "/a/first/{name}", p.show),
		edge("GET", "/b/first/{name}", p.show),
		edge("GET", "/b/{id}/last", p.show),
		edge("POST", "/body", p.body),
	)
	version := web.Route{Method: "GET", Pattern: "/version", Handle: p.show}
	api := web.Group("/api", []web.Middleware{p.layer("tenant")}, append([]web.Route{version}, v1...)...)
	outside := web.Route{Method: "GET", Pattern: "/outside", Handle: p.show}
	return web.NewServer(web.Options{
		Events: d, Routes: append([]web.Route{outside}, api...), MaxJSONBytes: 64 << 10,
		Global: []web.Middleware{p.layer("outer")}, Exceptions: []web.ExceptionHandler{p.trap},
	})
}

func run() error {
	f, err := os.OpenFile(os.Getenv("TRACE_FILE"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	app, err := (&recorder{out: json.NewEncoder(f)}).app()
	if err != nil {
		return err
	}
	s := &http.Server{Addr: "127.0.0.1:" + os.Getenv("PORT"), Handler: app, ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- s.ListenAndServe() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		limit, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return s.Shutdown(limit)
	}
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
