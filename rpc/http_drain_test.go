package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hyperf/hf/governance"
)

type drainWriter struct {
	*httptest.ResponseRecorder
	write func([]byte) (int, error)
}

func (w drainWriter) Write(b []byte) (int, error) { return w.write(b) }

type drainReader func([]byte) (int, error)

func (r drainReader) Read(p []byte) (int, error) { return r(p) }

func TestHTTPDrain(t *testing.T) {
	body := []byte(`{"jsonrpc":"2.0","id":"one","method":"/echo","params":[1]}`)
	post := func(s *Server, r io.Reader) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", r))
		return w
	}
	refused := func(t *testing.T, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("expected non-cacheable refusal, got %d %v", w.Code, w.Header())
		}
	}

	t.Run("body admission", func(t *testing.T) {
		s := fixture(t)
		// Begin draining between reads. Holding admission during body reads
		// would let a slow uploader delay completion indefinitely.
		tail := drainReader(func(p []byte) (int, error) {
			select {
			case <-s.BeginHTTPDrain():
			default:
				t.Fatal("partial body counted as active")
			}
			return copy(p, body[len(body)-1:]), io.EOF
		})
		refused(t, post(s, io.MultiReader(bytes.NewReader(body[:len(body)-1]), tail)))
		refused(t, post(s, drainReader(func([]byte) (int, error) { t.Fatal("read a rejected body"); return 0, io.EOF })))
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		if w.Code != 405 || w.Header().Get("Allow") != "POST" || s.recorder.Snapshot().Calls != 0 {
			t.Fatalf("method check or admission failed: %d %+v", w.Code, s.recorder.Snapshot())
		}
	})

	t.Run("read errors during drain", func(t *testing.T) {
		for _, want := range []int{http.StatusBadRequest, http.StatusRequestEntityTooLarge} {
			s := fixture(t)
			start := drainReader(func([]byte) (int, error) {
				s.BeginHTTPDrain()
				if want == http.StatusBadRequest {
					return 0, io.ErrUnexpectedEOF
				}
				return 0, io.EOF
			})
			w := post(s, io.MultiReader(start, bytes.NewReader(make([]byte, MaxBytes+1))))
			if w.Code != want || s.recorder.Snapshot().Calls != 0 {
				t.Fatalf("expected %d before admission, got %d", want, w.Code)
			}
		}
	})

	for _, mode := range []string{"success", "write failure"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := fixture(t)
				started, release := make(chan struct{}), make(chan struct{})
				unblock := sync.OnceFunc(func() { close(release) })
				defer unblock()
				rec := httptest.NewRecorder()
				w := drainWriter{rec, func(b []byte) (int, error) {
					close(started)
					<-release
					if mode == "write failure" {
						return 0, io.ErrClosedPipe
					}
					return rec.Write(b)
				}}
				go s.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body)))
				<-started
				done := s.BeginHTTPDrain()
				refused(t, post(s, bytes.NewReader(body)))
				select {
				case <-done:
					t.Fatal("drained during response write")
				default:
				}
				unblock()
				synctest.Wait()
				select {
				case <-done:
				default:
					t.Fatal("response still counted")
				}
				if s.BeginHTTPDrain() != done || s.recorder.Snapshot().Calls != 1 {
					t.Fatal("unexpected admission or changed signal")
				}
				if mode == "success" && !bytes.Contains(rec.Body.Bytes(), []byte(`"result":[1]`)) {
					t.Fatal(rec.Body.String())
				}
			})
		})
	}

	t.Run("cancel admitted call", func(t *testing.T) {
		s, _ := NewServer(time.Minute, nil)
		entered, stopped := make(chan struct{}), make(chan error, 1)
		if err := s.Handle("/echo", func(ctx context.Context, _ json.RawMessage) (any, error) {
			close(entered)
			<-ctx.Done()
			stopped <- ctx.Err()
			return nil, ctx.Err()
		}); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", bytes.NewReader(body))
		go s.ServeHTTP(httptest.NewRecorder(), req)
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("handler not running")
		}
		done := s.BeginHTTPDrain()
		select {
		case <-done:
			t.Fatal("drain completed with active handler")
		default:
		}
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("canceled handler blocked drain")
		}
		select {
		case err := <-stopped:
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		default:
			t.Fatal("missing cancellation")
		}
	})

	t.Run("transport isolation and retry", func(t *testing.T) {
		s := fixture(t)
		<-s.BeginHTTPDrain()
		host := httptest.NewServer(s)
		defer host.Close()
		attempts := 0
		c := Client{Timeout: 2 * time.Second, Policy: governance.Policy{Attempts: 3}, Transport: host.Client().Transport,
			Next: func() (string, error) { attempts++; return host.URL, nil }}
		_, err := c.Call(t.Context(), Call{Method: "/echo", Params: []int{1}})
		if !errors.Is(err, HTTPError(503)) || attempts != 1 || s.recorder.Snapshot().Calls != 0 {
			t.Fatalf("non-idempotent call: %d attempts, %v", attempts, err)
		}
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		for _, raw := range [][]byte{s.Respond(t.Context(), body), s.RespondHTTP(req, body)} {
			if !bytes.Contains(raw, []byte(`"result":[1]`)) {
				t.Fatal(string(raw))
			}
		}
		server, client := net.Pipe()
		var wg sync.WaitGroup
		defer wg.Wait()
		defer client.Close()
		wg.Go(func() {
			defer server.Close()
			s.serveTCPConn(t.Context(), server, 3*time.Second)
		})
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		raw, err := Exchange(ctx, client, body)
		if err != nil || !bytes.Contains(raw, []byte(`"result":[1]`)) {
			t.Fatalf("TCP reply: %s (%v)", raw, err)
		}
	})
}
