package kernel_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/config"
	"github.com/hyperf/hyperf-go/src/di"
	"github.com/hyperf/hyperf-go/src/event"
	"github.com/hyperf/hyperf-go/src/kernel"
	"github.com/hyperf/hyperf-go/src/web"
)

// Record attempts at the adapter boundary separately from bytes on the wire.
// net/http may buffer a small response even after the connection has closed.
type shutdownWriter struct {
	http.ResponseWriter
	record func(string)
}

func (w shutdownWriter) WriteHeader(status int) {
	w.record(fmt.Sprintf("status %d", status))
	w.ResponseWriter.WriteHeader(status)
}

func (w shutdownWriter) Write(p []byte) (int, error) {
	w.record("write")
	return w.ResponseWriter.Write(p)
}

func TestM36ShutdownHTTP(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		cause  error
	}{
		{"drain", http.StatusOK, nil},
		{"timeout", http.StatusRequestTimeout, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtimeEnv(t)
			if tc.cause != nil {
				t.Setenv("HF_SHUTDOWN_GRACE", "100ms")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			var trace []string
			record := func(step string) { trace = append(trace, step) }
			resource := di.NewScoped(func(context.Context) (int, func() error, error) {
				record("acquire")
				return 1, func() error { record("release"); return nil }, nil
			})
			provider := ownedResource(func() error { record("container"); return nil })
			app, err := kernel.Build(config.New(nil), new(event.NamedDispatcher), []di.Provider{provider}, func(a *kernel.App) error {
				for _, name := range []string{web.Handled, web.Terminated} {
					if err := a.Bus.On(name, 0, func(ctx context.Context, payload any) error {
						record(name)
						e := payload.(*web.RequestEvent)
						if !errors.Is(ctx.Err(), tc.cause) || !errors.Is(e.Err, tc.cause) || e.Response.Status != tc.status {
							t.Errorf("%s: context=%v error=%v status=%d", name, ctx.Err(), e.Err, e.Response.Status)
						}
						return nil
					}); err != nil {
						return err
					}
				}
				a.Routes = []web.Route{{Method: "GET", Pattern: "/", Handle: func(r *http.Request) (web.Response, error) {
					record("call")
					if _, err := resource.Get(r.Context()); err != nil {
						return web.Response{}, err
					}
					a.RequestShutdown()
					if tc.cause == nil {
						return web.Text(200, "ok"), nil
					}
					select {
					case <-r.Context().Done():
						return web.Response{}, r.Context().Err()
					case <-ctx.Done():
						return web.Response{}, errors.New("shutdown did not cancel the request")
					}
				}}}
				return a.Lifecycle.Append(kernel.Hook{Name: "http", Stop: func(ctx context.Context) error {
					record("stop")
					return ctx.Err()
				}})
			})
			if err != nil {
				t.Fatal(err)
			}
			handler := app.HTTP
			app.HTTP = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				handler.ServeHTTP(shutdownWriter{w, record}, r)
			})
			wire, err := runShutdownRequest(t, ctx, app)
			if tc.cause != nil {
				if !errors.Is(err, context.DeadlineExceeded) || len(wire) != 0 {
					t.Fatalf("forced close: RunContext=%v wire=%q", err, wire)
				}
			} else if err != nil || !strings.HasPrefix(string(wire), "HTTP/1.1 200 OK\r\n") || !strings.HasSuffix(string(wire), "\r\n\r\nok") {
				t.Fatalf("drain: RunContext=%v wire=%q", err, wire)
			}
			want := []string{"call", "acquire", web.Handled, fmt.Sprintf("status %d", tc.status), "write", web.Terminated, "release", "stop", "container"}
			if !slices.Equal(trace, want) {
				t.Fatalf("trace=%v want=%v", trace, want)
			}
			if err := app.Close(); err != nil || !slices.Equal(trace, want) {
				t.Fatalf("repeated close: err=%v trace=%v", err, trace)
			}
			t.Logf("wire bytes=%d trace=%v", len(wire), trace)
		})
	}
}

// Use a raw connection to rule out retries and distinguish a closed socket
// from a timeout response delivered to the client.
func runShutdownRequest(t *testing.T, ctx context.Context, app *kernel.App) ([]byte, error) {
	t.Helper()
	ready, done := make(output, 1), make(chan error, 1)
	go func() { done <- kernel.RunContext(ctx, app, nil, ready) }()
	var addr string
	select {
	case line := <-ready:
		addr = strings.TrimSpace(strings.TrimPrefix(line, "LISTEN "))
	case err := <-done:
		t.Fatal("early exit", err)
	case <-ctx.Done():
		t.Fatal("listener timeout")
	}
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: local\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	wire, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-done:
	case <-ctx.Done():
		t.Fatal("shutdown timeout")
	}
	return wire, err
}
