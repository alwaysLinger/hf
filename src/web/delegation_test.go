package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/hyperf/hyperf-go/src/di"
	"github.com/hyperf/hyperf-go/src/event"
)

// Each next runs the suffix again. Only the result returned by the outer
// middleware reaches the writer, even if an earlier call already succeeded.
func TestM36Delegate(t *testing.T) {
	conflict := &HTTPError{409, "conflict"}
	for _, tc := range []struct {
		mode   string
		calls  int32
		status int
		body   string
		err    error
	}{
		{"short-circuit", 0, 403, "denied", nil},
		{"once", 1, 201, "first", nil},
		{"twice", 2, 200, "second", nil},
		{"second-error", 2, 409, "conflict", conflict},
		{"concurrent", 2, 200, "second", nil},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			w := &countingRecorder{ResponseRecorder: httptest.NewRecorder()}
			var trace []string
			var file *os.File
			resource := di.NewScoped(func(context.Context) (*os.File, func() error, error) {
				f, err := os.CreateTemp(t.TempDir(), "scoped")
				if err != nil {
					return nil, nil, err
				}
				trace = append(trace, "open")
				return f, func() error {
					trace = append(trace, "release")
					return f.Close()
				}, nil
			})
			d := event.New()
			for _, name := range []string{Received, Handled, Terminated} {
				if err := d.On(name, 0, func(ctx context.Context, payload any) error {
					trace = append(trace, name)
					if name == Received {
						var err error
						file, err = resource.Get(ctx)
						return err
					}
					e := payload.(*RequestEvent)
					if e.Err != tc.err {
						t.Errorf("%s error: %v", name, e.Err)
					}
					if _, err := file.Stat(); err != nil {
						t.Errorf("%s lost scoped file: %v", name, err)
					}
					if name == Terminated && (w.headers != 1 || w.writes != 1) {
						t.Errorf("termination before single commit: headers=%d writes=%d", w.headers, w.writes)
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}

			var calls atomic.Int32
			entered, resume := make(chan struct{}), make(chan struct{})
			handle := func(r *http.Request) (Response, error) {
				n := calls.Add(1)
				if n == 1 && tc.mode == "concurrent" {
					close(entered)
					<-resume
				}
				if f, err := resource.Get(r.Context()); err != nil || f != file {
					t.Errorf("call %d lost request scope: %v", n, err)
				}
				if n == 1 {
					return Text(201, "first"), nil
				}
				if tc.mode == "second-error" {
					return Response{}, conflict
				}
				return Text(200, "second"), nil
			}
			delegate := func(next Handler) Handler {
				return func(r *http.Request) (Response, error) {
					switch tc.mode {
					case "short-circuit":
						return Text(403, "denied"), nil
					case "once":
						return next(r)
					case "concurrent":
						// Use a read-only, bodyless request and join the first
						// call before letting the request scope close.
						done := make(chan error, 1)
						go func() {
							_, err := next(r)
							done <- err
						}()
						select {
						case <-entered:
						case err := <-done:
							t.Fatalf("first call missed endpoint: %v", err)
						}
						defer func() {
							close(resume)
							if err := <-done; err != nil {
								t.Errorf("first call: %v", err)
							}
						}()
					default:
						if _, err := next(r); err != nil {
							return Response{}, err
						}
					}
					return next(r)
				}
			}
			app := mustServer(t, Options{
				Events: d, MaxJSONBytes: 256, Global: []Middleware{delegate},
				Routes: []Route{{Method: "GET", Pattern: "/", Handle: handle}},
			})
			app.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
			if calls.Load() != tc.calls || w.headers != 1 || w.writes != 1 || w.Code != tc.status || w.Body.String() != tc.body {
				t.Fatalf("calls=%d headers=%d writes=%d status=%d body=%q", calls.Load(), w.headers, w.writes, w.Code, w.Body)
			}
			if !slices.Equal(trace, []string{Received, "open", Handled, Terminated, "release"}) {
				t.Fatalf("lifecycle: %v", trace)
			}
			if _, err := file.Stat(); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("scoped file not closed: %v", err)
			}
		})
	}
}
