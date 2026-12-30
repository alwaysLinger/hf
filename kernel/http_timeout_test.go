package kernel_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/config"
	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/kernel"
	"github.com/hyperf/hf/web"
)

// Use one TCP client per server. Count completion outside the web adapter so
// even a read stalled before middleware counts as an active request.
func timeoutClient(t *testing.T, opts map[string]any, bind func(*kernel.App) error) (net.Conn, <-chan time.Time) {
	t.Helper()
	runtimeEnv(t)
	cfg := config.New(map[string]any{"http": opts})
	app, err := kernel.Build(cfg, new(event.NamedDispatcher), nil, bind)
	if err != nil {
		t.Fatal(err)
	}
	var active atomic.Int32
	completed := make(chan time.Time, 4)
	next := app.HTTP
	app.HTTP = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		active.Add(1)
		defer func() { active.Add(-1); completed <- time.Now() }()
		next.ServeHTTP(w, r)
	})
	ctx, stop := context.WithCancel(t.Context())
	ready, done := make(output, 1), make(chan error, 1)
	go func() { done <- kernel.RunContext(ctx, app, nil, ready) }()
	var addr string
	select {
	case line := <-ready:
		addr = strings.TrimSpace(strings.TrimPrefix(line, "LISTEN "))
	case err := <-done:
		stop()
		t.Fatal("early exit", err)
	case <-time.After(5 * time.Second):
		stop()
		t.Fatal("no listener")
	}
	t.Cleanup(func() {
		stop()
		select {
		case err := <-done:
			if err != nil || active.Load() != 0 {
				t.Errorf("shutdown: %v active=%d", err, active.Load())
			}
		case <-time.After(5 * time.Second):
			t.Error("shutdown stalled")
		}
	})
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, completed
}

const jsonRequest = "POST / HTTP/1.1\r\nHost: local\r\nContent-Type: application/json\r\nContent-Length: 2\r\n\r\n"

func TestHTTPTimeouts(t *testing.T) {
	const budget = 200 * time.Millisecond
	const ceiling = 2 * time.Second
	for _, phase := range []string{"read", "write", "idle"} {
		t.Run(phase, func(t *testing.T) {
			opts := map[string]any{phase + "_timeout": budget.String()}
			terminated := make(chan error, 1)
			c, complete := timeoutClient(t, opts, func(a *kernel.App) error {
				a.Routes = []web.Route{{Method: "POST", Pattern: "/", Handle: func(*http.Request) (web.Response, error) {
					if phase == "write" {
						return web.Response{Status: 200, Body: make([]byte, 8<<20)}, nil
					}
					return web.Text(200, "ok"), nil
				}}}
				return a.Bus.On(web.Terminated, 0, func(_ context.Context, v any) error {
					terminated <- v.(*web.RequestEvent).Err
					return nil
				})
			})
			body := "{}"
			if phase == "read" {
				body = "{"
			}
			if phase == "write" {
				if err := c.(*net.TCPConn).SetReadBuffer(4096); err != nil {
					t.Fatal(err)
				}
			}
			start := time.Now()
			if _, err := io.WriteString(c, jsonRequest+body); err != nil {
				t.Fatal(err)
			}
			var elapsed time.Duration
			if phase == "idle" {
				reader := bufio.NewReader(c)
				if err := c.SetReadDeadline(start.Add(ceiling)); err != nil {
					t.Fatal(err)
				}
				checkHTTPResponse(t, reader)
				start = <-complete
				if err := c.SetReadDeadline(start.Add(ceiling)); err != nil {
					t.Fatal(err)
				}
				if _, err := reader.ReadByte(); err != io.EOF {
					t.Fatalf("idle connection after %v: %v", time.Since(start), err)
				}
				elapsed = time.Since(start)
			} else {
				select {
				case end := <-complete:
					elapsed = end.Sub(start)
				case <-time.After(time.Until(start.Add(ceiling))):
					t.Fatalf("handler still active after %v", time.Since(start))
				}
				if phase == "write" {
					var timeout net.Error
					select {
					case err := <-terminated:
						if !errors.As(err, &timeout) || !timeout.Timeout() {
							t.Fatal("expected write timeout", err)
						}
					default:
						t.Fatal("missing termination event")
					}
				} else if len(terminated) != 0 {
					t.Fatal("partial JSON reached dispatch")
				}
			}
			t.Logf("%s timeout after %v", phase, elapsed)
			if elapsed < budget-80*time.Millisecond || elapsed > ceiling {
				t.Errorf("%s outside deadline tolerance: %v", phase, elapsed)
			}
		})
	}
}

func TestHTTPTimeoutControls(t *testing.T) {
	for _, mode := range []string{"upload", "keep_alive", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			opts := map[string]any{"read_timeout": "200ms", "idle_timeout": "0s"}
			c, complete := timeoutClient(t, opts, func(a *kernel.App) error {
				a.Routes = []web.Route{{Method: "POST", Pattern: "/", Handle: func(*http.Request) (web.Response, error) {
					return web.Text(200, "ok"), nil
				}}}
				if mode == "keep_alive" {
					return nil
				}
				return a.Bus.On(kernel.Boot, 0, func(context.Context, any) error {
					a.Config.Set("http.read_timeout", "5s")
					return nil
				})
			})
			if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(c, jsonRequest+"{"); err != nil {
				t.Fatal(err)
			}
			if mode == "cancel" {
				c.Close()
				select {
				case <-complete:
				case <-time.After(2 * time.Second):
					t.Fatal("handler still active after client cancellation")
				}
				return
			}
			if mode == "upload" {
				time.Sleep(350 * time.Millisecond)
			}
			if _, err := io.WriteString(c, "}"); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(c)
			checkHTTPResponse(t, reader)
			if mode == "keep_alive" {
				// A zero IdleTimeout in net/http would inherit the 200 ms read timeout.
				time.Sleep(350 * time.Millisecond)
				if _, err := io.WriteString(c, jsonRequest+"{}"); err != nil {
					t.Fatal(err)
				}
				checkHTTPResponse(t, reader)
			}
		})
	}
}

func checkHTTPResponse(t *testing.T, reader *bufio.Reader) {
	t.Helper()
	res, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != 200 || string(data) != "ok" || res.Close {
		t.Fatal("keep-alive response", res.Status, string(data), err)
	}
}
