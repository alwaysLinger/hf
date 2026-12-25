package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/hyperf/hyperf-go/src/di"
	"github.com/hyperf/hyperf-go/src/event"
)

type countingRecorder struct {
	*httptest.ResponseRecorder
	headers, writes int
}

func (w *countingRecorder) WriteHeader(code int) {
	w.headers++
	w.ResponseRecorder.WriteHeader(code)
}

func (w *countingRecorder) Write(body []byte) (int, error) {
	w.writes++
	return w.ResponseRecorder.Write(body)
}

// Fail only after the status and the first byte are committed.
type interruptedWriter struct {
	*httptest.ResponseRecorder
	mode   string
	status []int
	writes int
}

func (w *interruptedWriter) WriteHeader(code int) {
	w.status = append(w.status, code)
	w.ResponseRecorder.WriteHeader(code)
}

func (w *interruptedWriter) Write(body []byte) (int, error) {
	w.writes++
	n, _ := w.ResponseRecorder.Write(body[:1])
	switch w.mode {
	case "panic":
		panic(http.ErrAbortHandler)
	case "short":
		return n, nil
	default:
		return n, io.ErrClosedPipe
	}
}

func TestM21CommittedResponse(t *testing.T) {
	for _, mode := range []string{"write", "short", "panic", "mapped"} {
		t.Run(mode, func(t *testing.T) {
			var trace []string
			var final error
			var exceptionCalls int
			business := errors.New("business")
			resource := di.NewScoped(func(context.Context) (int, func() error, error) {
				return 1, func() error {
					trace = append(trace, "release")
					return nil
				}, nil
			})
			d := event.New()
			for _, name := range []string{Handled, Terminated} {
				if err := d.On(name, 0, func(ctx context.Context, p any) error {
					trace = append(trace, name)
					e := p.(*RequestEvent)
					if name == Handled {
						if (mode == "mapped" && e.Err != business) || (mode != "mapped" && e.Err != nil) {
							t.Errorf("unexpected pre-write error %v", e.Err)
						}
					} else {
						final = e.Err
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			layer := func(label string) Middleware {
				return func(next Handler) Handler {
					return func(r *http.Request) (Response, error) {
						trace = append(trace, "+"+label)
						defer func() { trace = append(trace, "-"+label) }()
						return next(r)
					}
				}
			}
			handle := func(r *http.Request) (Response, error) {
				if _, err := resource.Get(r.Context()); err != nil {
					return Response{}, err
				}
				if mode == "mapped" {
					return Response{}, business
				}
				return Text(201, "created"), nil
			}
			app := mustServer(t, Options{
				Events: d, MaxJSONBytes: 256, Global: []Middleware{layer("global")},
				Routes: []Route{{"GET", "/", handle, []Middleware{layer("route")}}},
				Exceptions: ExceptionChain{func(*http.Request, error) (Response, bool) {
					exceptionCalls++
					return Text(409, "conflict"), true
				}},
			})
			w := &interruptedWriter{ResponseRecorder: httptest.NewRecorder(), mode: mode}
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				app.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
			}()
			want, mappings := 201, 0
			if mode == "mapped" {
				want, mappings = 409, 1
				if !errors.Is(final, business) {
					t.Fatalf("lost endpoint error: %v", final)
				}
			}
			if !slices.Equal(w.status, []int{want}) || w.writes != 1 || w.Body.String() != "c" || exceptionCalls != mappings {
				t.Fatalf("status=%v writes=%d body=%q mappings=%d", w.status, w.writes, w.Body, exceptionCalls)
			}
			if !slices.Equal(trace, []string{"+global", "+route", "-route", "-global", Handled, Terminated, "release"}) {
				t.Fatalf("lifecycle: %v", trace)
			}
			if mode == "panic" {
				if recovered != http.ErrAbortHandler || final == nil || !strings.Contains(final.Error(), "response writer panicked") {
					t.Fatalf("panic=%v error=%v", recovered, final)
				}
				return
			}
			wantErr := io.ErrClosedPipe
			if mode == "short" {
				wantErr = io.ErrShortWrite
			}
			if recovered != nil || !errors.Is(final, wantErr) {
				t.Fatalf("panic=%v error=%v", recovered, final)
			}
		})
	}
}
