package configcenter

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestRunApolloLifecycle(t *testing.T) {
	const configPath = "/configs/shop/default/policy"
	const initial = `{"releaseKey":"r1","configurations":{}}`
	const notice = `[{"namespaceName":"policy","notificationId":7}]`
	apollo := Apollo{URL: "http://apollo.invalid", AppID: "shop", Cluster: "default", Namespace: "policy"}
	response := func(code int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	setup := func(t *testing.T, src Source) *Center {
		t.Helper()
		c, err := New(src, func(context.Context, Snapshot) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	for _, phase := range []string{"read", "wait"} {
		t.Run(phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				want := configPath
				if phase == "wait" {
					want = "/notifications/v2"
				}
				active := ""
				a := apollo
				a.Client = &http.Client{Transport: apolloTransport(func(r *http.Request) (*http.Response, error) {
					if phase == "wait" && r.URL.Path == configPath {
						return response(200, initial)
					}
					active = r.URL.Path
					<-r.Context().Done()
					active = ""
					return nil, r.Context().Err()
				})}
				c := setup(t, &a)
				// Restart with the same Center and client. Exercise exclusion in both directions.
				for i := range 2 {
					run := c.RunApollo
					if phase == "read" && i == 0 {
						run = c.Run
					}
					ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
					defer cancel()
					done := make(chan error, 1)
					go func() { done <- run(ctx, time.Second, func(err error) { t.Error(err) }) }()
					synctest.Wait()
					if active != want {
						t.Fatalf("blocked request = %q, want %q", active, want)
					}
					if err := c.Run(ctx, time.Second, nil); !errors.Is(err, ErrRunning) {
						t.Fatal("duplicate Run", err)
					}
					if err := c.RunApollo(ctx, time.Second, nil); !errors.Is(err, ErrRunning) {
						t.Fatal("duplicate RunApollo", err)
					}
					now := time.Now()
					cancel()
					if err := <-done; !errors.Is(err, context.Canceled) || active != "" || time.Since(now) != 0 {
						t.Fatal("request not released on cancellation", active, err)
					}
				}
			})
		})
	}

	t.Run("backoff", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			// Both a successful initial read and a confirmed notification
			// can immediately start Wait. All other responses must back off.
			steps := []struct {
				at   time.Duration
				code int
				body string
			}{
				{0, 503, ""},
				{time.Second, 200, initial}, {time.Second, 200, "[]"},
				{2 * time.Second, 304, ""},
				{3 * time.Second, 200, notice}, {3 * time.Second, 304, ""}, {3 * time.Second, 200, notice},
				{4 * time.Second, 503, ""},
			}
			start := time.Now()
			calls, failures := 0, 0
			a := apollo
			a.Client = &http.Client{Transport: apolloTransport(func(r *http.Request) (*http.Response, error) {
				if calls >= len(steps) || time.Since(start) != steps[calls].at {
					t.Errorf("unexpected poll %d at %v", calls, time.Since(start))
					cancel()
					return nil, context.Canceled
				}
				s := steps[calls]
				calls++
				return response(s.code, s.body)
			})}
			c := setup(t, a)
			done := make(chan error, 1)
			go func() { done <- c.RunApollo(ctx, time.Second, func(error) { failures++ }) }()
			const stop = 4500 * time.Millisecond
			<-time.After(stop) // Virtual time, halfway through the final retry.
			cancel()
			err := <-done
			if !errors.Is(err, context.Canceled) || calls != len(steps) || failures != 2 || time.Since(start) != stop {
				t.Fatal("unexpected retries or late cancellation", calls, failures, err)
			}
		})
	})

	t.Run("invalid", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			start := time.Now()
			a := apollo
			a.Client = &http.Client{Transport: apolloTransport(func(*http.Request) (*http.Response, error) {
				t.Error("unexpected request")
				return nil, ErrInvalid
			})}
			bad := a
			bad.URL = "http://apollo.invalid?extra=x"
			for _, src := range []Source{(*Apollo)(nil), File{}, SourceFunc(a.Fetch), bad} {
				if err := setup(t, src).RunApollo(ctx, time.Second, nil); !errors.Is(err, ErrInvalid) {
					t.Fatalf("source %T: %v", src, err)
				}
			}
			for _, retry := range []time.Duration{0, -1} {
				if err := setup(t, a).RunApollo(ctx, retry, nil); !errors.Is(err, ErrInvalid) {
					t.Fatal("retry interval", retry, err)
				}
			}

			if time.Since(start) != 0 {
				t.Fatal("invalid inputs retried")
			}
		})
	})
}
