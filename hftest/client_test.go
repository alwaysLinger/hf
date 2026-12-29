package hftest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hyperf/hf/config"
	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/kernel"
	"github.com/hyperf/hf/web"
)

func testBuild(bind func(*kernel.App) error) func() (*kernel.App, error) {
	return func() (*kernel.App, error) {
		return kernel.Build(config.New(nil), &event.NamedDispatcher{}, nil, bind)
	}
}

func TestClientLifecycle(t *testing.T) {
	type key struct{}
	var builds, stops int
	var app *kernel.App
	build := testBuild(func(a *kernel.App) error {
		app = a
		builds++
		var count atomic.Int32
		a.Routes = []web.Route{{Method: "GET", Pattern: "/", Handle: func(r *http.Request) (web.Response, error) {
			return web.Text(200, strconv.Itoa(int(count.Add(1)))), nil
		}}}
		a.Commands["counter read"] = func(ctx context.Context, args []string) (string, error) {
			if ctx.Value(key{}) != "scope" || !slices.Equal(args, []string{"two words", "--", ""}) {
				return "", errors.New("lost command arguments or context")
			}
			return strconv.Itoa(int(count.Load())), ctx.Err()
		}
		return a.Lifecycle.Append(kernel.Hook{Name: "counter", Stop: func(ctx context.Context) error {
			stops++
			return ctx.Err()
		}})
	})
	for i := 1; i <= 2; i++ {
		before := builds
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			c := New(t, build)
			if builds != before+1 || stops != before || c.App() != app {
				t.Fatal("unexpected application ownership")
			}
			ctx := context.WithValue(t.Context(), key{}, "scope")
			read := func(ctx context.Context) (string, error) {
				return c.Call(ctx, "counter read", "two words", "--", "")
			}
			if got, err := read(ctx); err != nil || got != "0" {
				t.Fatal("expected a fresh application")
			}
			var group sync.WaitGroup
			results := make([]*httptest.ResponseRecorder, 16)
			for j := range results {
				group.Go(func() { results[j] = c.Do(httptest.NewRequestWithContext(ctx, "GET", "/", nil)) })
			}
			group.Wait()
			seen := map[string]bool{}
			for _, r := range results {
				if r.Code != 200 || seen[r.Body.String()] {
					t.Fatal("responses must be independent")
				}
				seen[r.Body.String()] = true
			}
			if got, err := read(ctx); err != nil || got != "16" {
				t.Fatal("HTTP and commands must share one application")
			}
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			if _, err := read(canceled); !errors.Is(err, context.Canceled) {
				t.Fatal("lost command cancellation")
			}
			if _, err := c.Call(ctx, "counter", "read"); err == nil {
				t.Fatal("unexpected command resolution")
			}
		})
		if stops != builds {
			t.Fatal("cleanup did not finish")
		}
	}
}

func TestClientFailures(t *testing.T) {
	const option = "HFTEST_CLIENT_FAILURE"
	const secret = "synthetic-sensitive-value"
	if stage := os.Getenv(option); stage != "" {
		switch stage {
		case "builder":
			New(t, nil)
		case "app":
			New(t, func() (*kernel.App, error) { return nil, nil })
		default:
			New(t, testBuild(func(a *kernel.App) error {
				return a.Lifecycle.Append(kernel.Hook{
					Name: "resource",
					Start: func(context.Context) error {
						if stage == "start" {
							return errors.New(secret)
						}
						return nil
					},
					Stop: func(context.Context) error {
						fmt.Println("resource released")
						if stage == "stop" {
							return errors.New(secret)
						}
						return nil
					},
				})
			}))
		}
		if stage == "early" {
			t.Fatal("early test failure")
		}
		if stage != "stop" {
			t.Fatal("New returned unexpectedly")
		}
		return
	}
	for _, tc := range []struct {
		stage, message string
		releases       int
	}{
		{"builder", "hftest: nil builder", 0},
		{"app", "hftest: builder returned a nil application", 0},
		{"start", "hftest: application build failed", 1},
		{"stop", "hftest: application close failed", 1},
		{"early", "early test failure", 1},
	} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestClientFailures$", "-test.v", "-test.timeout=15s")
		cmd.Env = append(os.Environ(), option+"="+tc.stage)
		out, err := cmd.CombinedOutput()
		log := string(out)
		if err == nil || !strings.Contains(log, "--- FAIL: TestClientFailures") || !strings.Contains(log, tc.message) ||
			strings.Contains(log, "New returned unexpectedly") || strings.Contains(log, secret) ||
			strings.Contains(log, "panic:") || strings.Contains(log, "WARNING: DATA RACE") ||
			strings.Count(log, "resource released") != tc.releases {
			t.Errorf("%s: expected test failure with safe diagnostics and %d releases", tc.stage, tc.releases)
		}
	}
}
