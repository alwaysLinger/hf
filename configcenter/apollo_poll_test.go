package configcenter_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hyperf/hf/configcenter"
)

func TestApolloPoll(t *testing.T) {
	t.Run("protocol", testApolloProtocol)
	for _, op := range []string{"rollback", "manual"} {
		t.Run(op, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { testApolloInFlight(t, op == "rollback") })
		})
	}
}

func notice(id int) string {
	return fmt.Sprintf(`[{"namespaceName":"rpc","notificationId":%d}]`, id)
}

const (
	pollV1 = `{"releaseKey":"r1","configurations":{"n":"1"}}`
	pollV2 = `{"releaseKey":"r2","configurations":{"n":"2"}}`
	pollV3 = `{"releaseKey":"r3","configurations":{"n":"3"}}`
)

func pollReply(w http.ResponseWriter, reply string) {
	switch reply {
	case "304":
		w.WriteHeader(http.StatusNotModified)
	case "503":
		w.WriteHeader(http.StatusServiceUnavailable)
	default:
		fmt.Fprint(w, reply)
	}
}

func testApolloProtocol(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// Only a successful configuration read can acknowledge a new notification.
	steps := [][2]string{
		{"get ", pollV1},
		{notice(-1), "304"},
		{notice(-1), `[{"namespaceName":"other","notificationId":90}]`},
		{notice(-1), notice(7)}, {"get r1", "304"},
		{notice(7), notice(7)},
		{notice(7), notice(8)}, {"get r1", pollV2}, // rejected by apply
		{notice(7), notice(8)}, {"get r1", "503"},
		{notice(7), notice(8)}, {"get r1", `{"releaseKey":"r1","configurations":{"n":"3"}}`},
		{notice(7), notice(8)}, {"get r1", pollV2},
		{notice(8), "done"},
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		key := q.Get("notifications")
		switch r.URL.Path {
		case "/configs/shop/default/rpc":
			key = "get " + q.Get("releaseKey")
		case "/notifications/v2":
			if q.Get("appId") != "shop" || q.Get("cluster") != "default" {
				t.Error("wrong application", q)
			}
		default:
			t.Error("unexpected path", r.URL.Path)
		}
		i := int(calls.Add(1)) - 1
		if i >= len(steps) || steps[i][0] != key {
			t.Errorf("unexpected request %d: %s", i, key)
			cancel()
			return
		}
		if steps[i][1] == "done" {
			cancel()
			return
		}
		pollReply(w, steps[i][1])
	}))
	defer srv.Close()
	rejected := errors.New("rejected")
	var applied []string
	var failures []error
	a := configcenter.Apollo{URL: srv.URL, AppID: "shop", Cluster: "default", Namespace: "rpc"}
	c, err := configcenter.New(a, func(_ context.Context, s configcenter.Snapshot) error {
		if s.Version == "r2" && len(failures) == 0 {
			return rejected
		}
		applied = append(applied, s.Version)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = c.RunApollo(ctx, time.Millisecond, func(err error) { failures = append(failures, err) })
	if !errors.Is(err, context.Canceled) || int(calls.Load()) != len(steps) || !slices.Equal(applied, []string{"r1", "r2"}) {
		t.Fatal("poll", err, calls.Load(), applied)
	}
	if len(failures) != 3 || !errors.Is(failures[0], rejected) || !strings.Contains(failures[1].Error(), "503") || !errors.Is(failures[2], configcenter.ErrConflict) {
		t.Fatal("notification failures", failures)
	}
}

type pollTransport func(*http.Request) (*http.Response, error)

func (f pollTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The in-memory transport lets synctest stop the loop at the first Wait
// and again after it has processed the response, without timing the network.
func testApolloInFlight(t *testing.T, rollback bool) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	release, acknowledged := make(chan struct{}), make(chan struct{})
	replies := []string{pollV1, pollV2, "304"}
	wantKeys := []string{"", "r1", "r2"}
	wantWaits := []string{notice(-1), notice(7)}
	wantApplied := []string{"r1", "r2"}
	if rollback {
		replies = []string{pollV1, pollV2, "503", pollV3, "304"}
		wantKeys = []string{"", "r1", "r1", "r1", "r3"}
		wantWaits = []string{notice(-1), notice(-1), notice(7)}
		wantApplied = []string{"r1", "r2", "r1", "r3"}
	}
	var keys, waits, applied []string
	client := &http.Client{Transport: pollTransport(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		w := httptest.NewRecorder()
		if id := q.Get("notifications"); id != "" {
			waits = append(waits, id)
			if len(waits) == 1 {
				select {
				case <-release:
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
			}
			if id == notice(7) || len(waits) > len(wantWaits) {
				close(acknowledged)
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			pollReply(w, notice(7))
		} else {
			keys = append(keys, q.Get("releaseKey"))
			if len(keys) > len(replies) {
				cancel()
				return nil, errors.New("extra refresh")
			}
			pollReply(w, replies[len(keys)-1])
		}
		return w.Result(), nil
	})}
	a := &configcenter.Apollo{URL: "http://apollo.test", AppID: "shop", Cluster: "default", Namespace: "rpc", Client: client}
	c, err := configcenter.NewWithHistory(a, func(_ context.Context, s configcenter.Snapshot) error {
		applied = append(applied, s.Version)
		return nil
	}, 3)
	if err != nil {
		t.Fatal(err)
	}
	refresh := func() {
		t.Helper()
		if changed, err := c.Refresh(ctx); err != nil || !changed {
			t.Fatal("manual refresh", changed, err)
		}
	}
	if rollback {
		refresh() // r1, so the loop's initial refresh can create history.
	}
	done := make(chan error, 1)
	const retry = time.Second
	go func() { done <- c.RunApollo(ctx, retry, nil) }()
	synctest.Wait()
	if !slices.Equal(waits, []string{notice(-1)}) {
		t.Fatal("initial wait", waits)
	}
	if rollback {
		if err := c.Rollback(ctx, "r2", "r1"); err != nil {
			t.Fatal("rollback during wait", err)
		}
	} else {
		refresh()
	}
	close(release)
	synctest.Wait()
	if rollback {
		if !c.Pinned() || len(applied) != 3 || len(keys) != 2 || len(waits) != 1 {
			t.Fatal("notification escaped pin", applied, keys, waits)
		}
		if err := c.Resume(ctx, "r1"); err == nil || !c.Pinned() {
			t.Fatal("failed resume lost pin", err)
		}
		<-time.After(3 * retry) // Advance the synctest clock across several retries.
		synctest.Wait()
		if !c.Pinned() || len(applied) != 3 || len(keys) != 3 || len(waits) != 1 {
			t.Fatal("polled while pinned", applied, keys, waits)
		}
		if err := c.Resume(ctx, "r1"); err != nil || c.Pinned() {
			t.Fatal("resume", err)
		}
	}
	select {
	case <-acknowledged:
	case <-ctx.Done():
		t.Fatal("missing acknowledgment", ctx.Err())
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal("poll", err)
	}
	if !slices.Equal(keys, wantKeys) || !slices.Equal(waits, wantWaits) || !slices.Equal(applied, wantApplied) {
		t.Fatal("release keys, notifications and applied versions", keys, waits, applied)
	}
}
