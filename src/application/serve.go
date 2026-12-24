// Package application owns the HTTP server and the lifetime of its dependencies.
package application

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

// Drainer closes upgraded connections that net/http can no longer see.
// Drain is called after admission stops and before dependencies are released.
type Drainer interface {
	Drain(context.Context) error
}

// Serve takes ownership of ln and calls closeApp (if present) after the last
// synchronous handler returns. Canceling ctx starts a graceful shutdown. After
// grace, Serve closes connections and cancels all request contexts. A handler
// that still refuses to return must be dealt with by the process supervisor.
func Serve(ctx context.Context, ln net.Listener, handler http.Handler, closeApp func() error, grace time.Duration) (err error) {
	if closeApp != nil {
		defer func() { err = errors.Join(err, closeApp()) }()
	}
	if ln == nil {
		return errors.New("application: missing listener")
	}
	// net/http may discard the listener's Close error on Accept failure
	// or shutdown timeout. Keep it even when those failures coincide.
	closeListener := sync.OnceValue(ln.Close)
	defer func() {
		if e := closeListener(); e != nil && !errors.Is(err, e) {
			err = errors.Join(err, e)
		}
	}()
	if ctx == nil || handler == nil || grace <= 0 {
		return errors.New("application: require context, handler and positive shutdown grace")
	}
	if ctx.Err() != nil {
		return nil
	}

	// Preserve context values without passing the stop signal to active requests.
	requests, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	var admission sync.Mutex
	var active sync.WaitGroup
	draining := false
	srv := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return requests },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			admission.Lock()
			if draining || ctx.Err() != nil {
				admission.Unlock()
				http.Error(w, "shutting down", http.StatusServiceUnavailable)
				return
			}
			active.Add(1)
			admission.Unlock()
			defer active.Done()
			handler.ServeHTTP(w, r)
		}),
	}
	var serveErr error
	exited := make(chan struct{})
	go func() {
		serveErr = srv.Serve(ownedListener{ln, closeListener})
		close(exited)
	}()
	select {
	case <-ctx.Done():
	case <-exited: // even a permanent Accept error may leave live requests
	}

	// No Add may race a Wait on a zero counter, including on a connection
	// accepted just before the listener closed.
	admission.Lock()
	draining = true
	admission.Unlock()
	limit, stop := context.WithTimeout(context.Background(), grace)
	defer stop()
	var drainErr error
	if d, ok := handler.(Drainer); ok {
		drainErr = d.Drain(limit)
	}
	shutdownErr := srv.Shutdown(limit)
	<-exited
	if serveErr == http.ErrServerClosed && ctx.Err() != nil {
		serveErr = nil
	}
	if shutdownErr != nil {
		shutdownErr = errors.Join(shutdownErr, srv.Close())
	}
	cancel()
	// Server.Close closes sockets but does not join the handlers.
	active.Wait()
	return errors.Join(serveErr, drainErr, shutdownErr)
}

type ownedListener struct {
	net.Listener
	closeOnce func() error
}

func (ln ownedListener) Close() error { return ln.closeOnce() }
