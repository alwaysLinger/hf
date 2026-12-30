// Package web is a buffered HTTP adapter for synchronous Hyperf-style endpoints.
package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/invocation"
	"github.com/hyperf/hf/validation"
)

const (
	Received   = "http.RequestReceived"
	Handled    = "http.RequestHandled"
	Terminated = "http.RequestTerminated"
)

type RequestEvent struct {
	Request  *http.Request
	Response *Response
	// At Terminated, Err also reports synchronous response write failures.
	Err error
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
	limit    int64
}

// Inputs and fault observers share one request context. A handler may
// be wrapped directly without declaring middleware on its Route.
type requestKey struct{}
type requestState struct {
	input   Input
	reports requestReports
}

// New compiles immutable chains. The v1 subset accepts literal segments and
// full-segment {name} parameters, with static routes before dynamic routes.
func New(events Events, routes []Route, global []Middleware, handlers ...ExceptionHandler) (*App, error) {
	return build(Options{Events: events, Routes: routes, Global: global, Exceptions: handlers})
}

func build(opts Options) (*App, error) {
	events, routes, global, handlers := opts.Events, opts.Routes, opts.Global, opts.Exceptions
	strict := opts.MaxJSONBytes > 0
	if events == nil {
		return nil, errors.New("missing dispatcher")
	}
	var list []compiled
	seen := map[string]bool{}
	order := map[methodGroup]int{}
	for _, route := range routes {
		if strict {
			route.Method = strings.ToUpper(route.Method)
			if strings.ContainsAny(route.Pattern, "[]?#") || strings.ContainsAny(route.Method, " */\r\n\t") {
				return nil, fmt.Errorf("unsupported route %s %q", route.Method, route.Pattern)
			}
		}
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
			if strict && !parameter.MatchString(s[1:len(s)-1]) {
				return nil, fmt.Errorf("invalid parameter %s", s)
			}
			names[s] = true
			shape[i] = "{}"
		}
		key := route.Method + " " + strings.Join(shape, "/")
		if seen[key] {
			return nil, fmt.Errorf("duplicate route %q", key)
		}
		seen[key] = true
		group := methodGroup{route.Method, len(names) > 0}
		if _, ok := order[group]; !ok {
			order[group] = len(order)
		}
		if strict && !group.dynamic {
			for _, previous := range list {
				if previous.method == route.Method && previous.dynamic && previous.matches(parts) {
					return nil, fmt.Errorf("static route %s is shadowed by %s", key, previous.pattern)
				}
			}
		}
		h, err := chain(route.Handle, global, route.Middleware)
		if err != nil {
			return nil, err
		}
		list = append(list, compiled{group, route.Pattern, parts, h})
	}
	for _, h := range handlers {
		if h == nil {
			return nil, errors.New("nil exception handler")
		}
	}
	slices.SortStableFunc(list, func(a, b compiled) int {
		if a.dynamic == b.dynamic {
			if strict {
				// FastRoute scans methods in insertion order within
				// each of the static and variable route tables.
				return order[a.methodGroup] - order[b.methodGroup]
			}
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
	return &App{limit: opts.MaxJSONBytes, events: events, handlers: slices.Clone(handlers), resolve: func(r *http.Request) Handler {
		h, allowed := find(list, r, strict)
		if h != nil {
			return h
		}
		// A miss has no local template. Do not expose an outer mux's pattern
		// as a match to the global middleware or lifecycle observers.
		r.Pattern = ""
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
	methodGroup
	pattern string
	parts   []string
	handle  Handler
}

func find(list []compiled, r *http.Request, strict bool) (Handler, []string) {
	parts := strings.Split(r.URL.EscapedPath(), "/")
	var fallback *compiled
	var allowed []string
	var last methodGroup
	for i := range list {
		item := &list[i]
		if !item.matches(parts) {
			continue
		}
		if item.method == r.Method {
			item.bind(r, parts)
			return item.handle, nil
		}
		if r.Method == "HEAD" && item.method == "GET" && fallback == nil {
			fallback = item
		}
		// Static and dynamic tables may each contribute the same method.
		if (strict && item.methodGroup != last) || (!strict && !slices.Contains(allowed, item.method)) {
			last = item.methodGroup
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
	r.Pattern = c.pattern
	for j, s := range c.parts {
		if strings.HasPrefix(s, "{") {
			r.SetPathValue(s[1:len(s)-1], parts[j])
		}
	}
}

func (a *App) handleError(r *http.Request, err error) (res Response) {
	defer func() {
		if recover() != nil {
			// The exception handler itself failed. Do not recurse.
			log.Print("web: panic in exception handler")
			res = Text(400, "")
		}
	}()
	defer applyErrorHeaders(&res, err)
	for _, handler := range a.handlers {
		if result, ok := handler(r, err); ok {
			return result
		}
	}
	if a.limit > 0 {
		var fields *validation.Errors
		switch {
		case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
			return Text(408, "Request Timeout")
		case errors.Is(err, validation.ErrUnauthorized):
			return Text(403, http.StatusText(403))
		case errors.As(err, &fields) && fields != nil:
			return Text(422, http.StatusText(422))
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
	if a.limit > 0 && r.Context().Err() != nil {
		return Response{}, r.Context().Err()
	}
	return handler(r)
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx, scope := invocation.Begin(r.Context(), invocation.HTTP, r.Method)
	// Close after Terminated, including early parse errors and panics.
	defer func() {
		if scope.Close() != nil {
			// The response has already been committed.
			log.Print("web: HTTP scope cleanup failed")
		}
	}()
	state := new(requestState)
	r = r.Clone(context.WithValue(ctx, requestKey{}, state))
	if a.limit > 0 {
		var err error
		state.input, err = prepareInput(r, a.limit)
		if err != nil {
			// Parsing precedes dispatch. There is no lifecycle yet.
			result := a.handleError(r, err)
			if result.Status < 200 || result.Status > 599 {
				result = Text(500, "Invalid response")
			}
			emit(w, r, result)
			return
		}
	}
	res, err := a.call(r)
	if err != nil {
		res = a.handleError(r, err)
	}
	if res.Status < 200 || res.Status > 599 {
		res = Text(500, "Invalid response")
		err = errors.New("invalid response status")
	}
	state.reports.finish(res.Status, err)
	notify := func(name string) {
		defer func() {
			if recover() != nil {
				log.Printf("%s: listener panic", name)
			}
		}()
		build := func() any {
			e := &RequestEvent{Request: r, Response: &res, Err: err}
			if a.limit > 0 {
				// Isolate each phase from the buffered response.
				snapshot := res
				snapshot.Headers = res.Headers.Clone()
				snapshot.Body = slices.Clone(res.Body)
				e.Response = &snapshot
			}
			return e
		}
		// An adapter embedding a Dispatcher may override Dispatch. Only
		// the built-in buses can safely skip constructing an unused payload.
		var dispatchErr error
		switch d := a.events.(type) {
		case *event.Dispatcher:
			dispatchErr = d.DispatchLazy(r.Context(), name, build)
		case *event.NamedDispatcher:
			dispatchErr = d.DispatchLazy(r.Context(), name, build)
		default:
			dispatchErr = d.Dispatch(r.Context(), name, build())
		}
		if dispatchErr != nil {
			log.Printf("%s: listener failed", name)
		}
	}
	defer notify(Terminated)
	notify(Handled)
	// A second response would corrupt the bytes already sent. Report a
	// writer panic to observers, then let net/http abort the connection.
	defer func() {
		if p := recover(); p != nil {
			err = errors.Join(err, errors.New("web: response writer panicked"))
			panic(p)
		}
	}()
	if writeErr := emit(w, r, res); writeErr != nil {
		err = errors.Join(err, writeErr)
	}
}

func emit(w http.ResponseWriter, r *http.Request, res Response) error {
	for k, values := range res.Headers {
		for _, v := range values {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(res.Status)
	if r.Method != "HEAD" && res.Status != 204 && res.Status != 304 {
		n, err := w.Write(res.Body)
		if err != nil {
			return err
		}
		if n != len(res.Body) {
			return io.ErrShortWrite
		}
	}
	return nil
}
