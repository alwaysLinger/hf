// Package web is a buffered HTTP adapter for synchronous Hyperf-style endpoints.
package web

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"example.org/hyperf-go/contextx"
)

const (
	Received   = "http.RequestReceived"
	Handled    = "http.RequestHandled"
	Terminated = "http.RequestTerminated"
)

type RequestEvent struct {
	Request  *http.Request
	Response *Response
	Err      error
}

type Response struct {
	Status  int
	Headers http.Header
	Body    []byte
}

func Text(status int, body string) Response {
	return Response{status, http.Header{"Content-Type": {"text/plain; charset=utf-8"}}, []byte(body)}
}

type Handler func(*http.Request) (Response, error)
type Middleware func(Handler) Handler
type ExceptionHandler func(*http.Request, error) (Response, bool)
type Route struct {
	Method, Pattern string
	Handle          Handler
	Middleware      []Middleware
}
type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string { return e.Message }

type Events interface {
	Dispatch(context.Context, string, any) error
}

type App struct {
	events   Events
	resolve  func(*http.Request) Handler
	handlers []ExceptionHandler
}

// New compiles immutable chains. The v1 subset accepts literal segments and
// full-segment {name} parameters, with static routes before dynamic routes.
func New(events Events, routes []Route, global []Middleware, handlers ...ExceptionHandler) (*App, error) {
	if events == nil {
		return nil, errors.New("missing dispatcher")
	}
	var list []compiled
	seen := map[string]bool{}
	for _, route := range routes {
		if route.Method == "" || route.Handle == nil || !strings.HasPrefix(route.Pattern, "/") {
			return nil, fmt.Errorf("invalid route %q", route.Pattern)
		}
		names := map[string]bool{}
		parts := strings.Split(route.Pattern, "/")
		shape := slices.Clone(parts)
		for i, s := range parts {
			if !strings.ContainsAny(s, "{}") {
				continue
			}
			if len(s) < 3 || s[0] != '{' || s[len(s)-1] != '}' || strings.ContainsAny(s[1:len(s)-1], "{}: ") || names[s] {
				return nil, fmt.Errorf("invalid segment %s", s)
			}
			names[s] = true
			shape[i] = "{}"
		}
		key := route.Method + " " + strings.Join(shape, "/")
		if seen[key] {
			return nil, fmt.Errorf("duplicate route %q", key)
		}
		seen[key] = true
		h, err := chain(route.Handle, global, route.Middleware)
		if err != nil {
			return nil, err
		}
		list = append(list, compiled{route.Method, parts, len(names) > 0, h})
	}
	for _, h := range handlers {
		if h == nil {
			return nil, errors.New("nil exception handler")
		}
	}
	slices.SortStableFunc(list, func(a, b compiled) int {
		if a.dynamic == b.dynamic {
			return 0
		}
		if a.dynamic {
			return 1
		}
		return -1
	})
	// Even a miss passes through the global middleware. The error belongs to
	// the innermost handler and must not look like a successful response.
	type failureKey struct{}
	miss, err := chain(func(r *http.Request) (Response, error) {
		failure, ok := r.Context().Value(failureKey{}).(*HTTPError)
		if !ok {
			return Response{}, errors.New("middleware removed the route context")
		}
		return Response{}, failure
	}, global)
	if err != nil {
		return nil, err
	}
	return &App{events: events, handlers: slices.Clone(handlers), resolve: func(r *http.Request) Handler {
		h, allowed := find(list, r)
		if h != nil {
			return h
		}
		failure := &HTTPError{404, "Not Found"}
		if len(allowed) > 0 {
			failure = &HTTPError{405, "Allow: " + strings.Join(allowed, ", ")}
		}
		return func(r *http.Request) (Response, error) {
			return miss(r.WithContext(context.WithValue(r.Context(), failureKey{}, failure)))
		}
	}}, nil
}

func chain(h Handler, groups ...[]Middleware) (Handler, error) {
	for _, group := range slices.Backward(groups) {
		for _, wrap := range slices.Backward(group) {
			if wrap == nil {
				return nil, errors.New("nil middleware")
			}
			h = wrap(h)
			if h == nil {
				return nil, errors.New("nil wrapped handler")
			}
		}
	}
	return h, nil
}

type compiled struct {
	method  string
	parts   []string
	dynamic bool
	handle  Handler
}

func find(list []compiled, r *http.Request) (Handler, []string) {
	parts := strings.Split(r.URL.EscapedPath(), "/")
	var fallback *compiled
	var allowed []string
	for i := range list {
		item := &list[i]
		if len(item.parts) != len(parts) {
			continue
		}
		ok := true
		for j, s := range item.parts {
			if strings.HasPrefix(s, "{") {
				ok = parts[j] != ""
			} else {
				ok = s == parts[j]
			}
			if !ok {
				break
			}
		}
		if !ok {
			continue
		}
		if item.method == r.Method {
			item.bind(r, parts)
			return item.handle, nil
		}
		if r.Method == "HEAD" && item.method == "GET" && fallback == nil {
			fallback = item
		}
		if !slices.Contains(allowed, item.method) {
			allowed = append(allowed, item.method)
		}
	}
	if fallback != nil {
		fallback.bind(r, parts)
		return fallback.handle, nil
	}
	return nil, allowed
}

func (c *compiled) bind(r *http.Request, parts []string) {
	for j, s := range c.parts {
		if strings.HasPrefix(s, "{") {
			r.SetPathValue(s[1:len(s)-1], parts[j])
		}
	}
}
func (a *App) handleError(r *http.Request, err error) Response {
	for _, handler := range a.handlers {
		if result, ok := handler(r, err); ok {
			return result
		}
	}
	var he *HTTPError
	if errors.As(err, &he) {
		return Text(he.Status, he.Message)
	}
	return Text(500, "Internal Server Error")
}

func (a *App) call(r *http.Request) (res Response, err error) {
	defer func() {
		if x := recover(); x != nil {
			err = fmt.Errorf("request panic: %v", x)
		}
	}()
	handler := a.resolve(r)
	if err = a.events.Dispatch(r.Context(), Received, &RequestEvent{Request: r}); err != nil {
		return Response{}, err
	}
	return handler(r)
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := contextx.New(r.Context())
	r = r.Clone(ctx)
	res, err := a.call(r)
	if err != nil {
		res = a.handleError(r, err)
	}
	if res.Status < 200 || res.Status > 599 {
		res = Text(500, "Invalid response")
		err = errors.New("invalid response status")
	}
	notify := func(name string) {
		e := &RequestEvent{Request: r, Response: &res, Err: err}
		if e := a.events.Dispatch(ctx, name, e); e != nil {
			log.Printf("%s: %v", name, e)
		}
	}
	defer notify(Terminated)
	notify(Handled)
	for k, values := range res.Headers {
		for _, v := range values {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(res.Status)
	if r.Method != "HEAD" && res.Status != 204 && res.Status != 304 {
		_, _ = w.Write(res.Body)
	}
}
