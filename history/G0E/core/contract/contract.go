// Package contract checks externally visible behavior and ordered traces.
package contract

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"g0e.local/core"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type Builder func(*core.Env) (*core.App, func(), error)
type Bind func(*core.App) http.Handler

func Run(t *testing.T, bind Bind) {
	for _, pair := range []struct {
		name  string
		build Builder
	}{{"manual", core.Build}, {"generated", core.BuildGenerated}} {
		t.Run(pair.name, func(t *testing.T) { One(t, pair.build, bind) })
	}
}
func One(t *testing.T, build Builder, bind Bind) {
	setup := func(t *testing.T, e *core.Env) (*core.App, http.Handler) {
		a, closeFn, err := build(e)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(closeFn)
		h := bind(a)
		if sh, ok := h.(interface{ Shutdown() error }); ok {
			t.Cleanup(func() {
				if err := sh.Shutdown(); err != nil {
					t.Error(err)
				}
			})
		}
		e.Reset()
		return a, h
	}
	e := new(core.Env)
	a, h := setup(t, e)
	ctx := context.WithValue(context.Background(), core.AuditKey{}, "case")
	invoke := func(t *testing.T, h http.Handler, c context.Context, path, body string, want int) core.Result {
		req := httptest.NewRequestWithContext(c, "POST", "/v1/leads"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("expected %d, received %d %s", want, w.Code, w.Body.String())
		}
		var r core.Result
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	check := func(t *testing.T, e *core.Env, tags string) {
		t.Helper()
		var got []string
		for _, s := range e.Read() {
			if s.Trace != "case" {
				t.Fatalf("lost context: %+v", s)
			}
			got = append(got, s.Tag)
		}
		if !slices.Equal(got, strings.Fields(tags)) {
			t.Fatalf("got %v want %s", got, tags)
		}
	}
	const ok = "enter validate save index:submit notify:submit audit:ok"
	const duplicate = "enter validate save audit:ok"
	const invalid = "enter validate audit:error"
	const failed = "enter validate save audit:error"
	const panicTrace = "enter validate save recover audit:error"
	for _, s := range []struct {
		name, path, id string
		code           int
		trace          string
	}{
		{"submit", "", "first", 200, ok}, {"retry", "/retry", "retry", 200, "enter validate save index:retry notify:retry audit:ok"},
		{"invalid", "", "", 422, invalid}, {"malformed", "", "", 400, ""}, {"unknown", "/none", "x", 404, ""},
		{"backend", "", "fail", 503, failed}, {"panic", "", "panic", 500, panicTrace}, {"canceled", "", "cancel", 504, invalid}, {"expired", "", "expired", 504, invalid},
	} {
		t.Run(s.name, func(t *testing.T) {
			e.Reset()
			c := ctx
			if s.name == "canceled" {
				x, cancel := context.WithCancel(c)
				cancel()
				c = x
			}
			if s.name == "expired" {
				x, cancel := context.WithDeadline(c, time.Now().Add(-time.Second))
				defer cancel()
				c = x
			}
			body := fmt.Sprintf(`{"id":%q}`, s.id)
			if s.name == "malformed" {
				body = "{"
			}
			r := invoke(t, h, c, s.path, body, s.code)
			if s.code == 200 && (r.ID != s.id || !r.Changed || r.Operation != s.name) {
				t.Fatal(r)
			}
			check(t, e, s.trace)
		})
	}
	for _, s := range []struct {
		name, id string
		err      error
		trace    string
	}{
		{"consumer", "consume", nil, ok}, {"consumeInvalid", "", core.ErrInvalid, invalid}, {"consumeStore", "fail", core.ErrStore, failed},
		{"consumePanic", "panic", core.ErrPanic, panicTrace}, {"consumeCanceled", "gone", context.Canceled, invalid},
	} {
		t.Run(s.name, func(t *testing.T) {
			e.Reset()
			c := ctx
			if s.err == context.Canceled {
				x, cancel := context.WithCancel(ctx)
				cancel()
				c = x
			}
			out, err := a.Consume(c, core.Input{ID: s.id})
			if !errors.Is(err, s.err) || (err == nil && (!out.Changed || out.Operation != "submit")) {
				t.Fatal(out, err)
			}
			check(t, e, s.trace)
		})
	}
	t.Run("cross", func(t *testing.T) {
		e.Reset()
		r := invoke(t, h, ctx, "", `{"id":"cross"}`, 200)
		out, err := a.Consume(ctx, core.Input{ID: "cross"})
		if !r.Changed || out.Changed || err != nil {
			t.Fatal(out, err)
		}
		check(t, e, ok+" "+duplicate)
	})
	t.Run("instance", func(t *testing.T) {
		other := new(core.Env)
		target, _ := setup(t, other)
		for _, app := range []*core.App{a, target} {
			out, err := app.Submit(ctx, core.Input{ID: "iso"})
			if err != nil || !out.Changed {
				t.Fatal(out, err)
			}
		}
		check(t, other, ok)
	})
	t.Run("stop", func(t *testing.T) {
		env := &core.Env{Stop: true}
		_, handler := setup(t, env)
		invoke(t, handler, ctx, "", `{"id":"stop"}`, 200)
		check(t, env, "enter validate save index:submit audit:ok")
	})
	t.Run("listener_failure", func(t *testing.T) {
		env := &core.Env{ObserverError: true}
		target, handler := setup(t, env)
		invoke(t, handler, ctx, "", `{"id":"bad-listener"}`, 502)
		out, err := target.Consume(ctx, core.Input{ID: "bad-listener"})
		if err != nil || out.Changed {
			t.Fatal(out, err)
		}
		// Characterize the gap. A duplicate cannot repair a failed notification.
		check(t, env, "enter validate save index:submit audit:error "+duplicate)
	})
	t.Run("concurrent", func(t *testing.T) {
		e.Reset()
		var wg sync.WaitGroup
		var changes atomic.Int32
		for i := range 12 {
			wg.Go(func() {
				c := context.WithValue(ctx, core.AuditKey{}, fmt.Sprint(i))
				out, err := a.Consume(c, core.Input{ID: "concurrent"})
				if err != nil {
					t.Error(err)
				}
				if out.Changed {
					changes.Add(1)
				}
			})
		}
		wg.Wait()
		grouped := map[string][]string{}
		for _, s := range e.Read() {
			grouped[s.Trace] = append(grouped[s.Trace], s.Tag)
		}
		if changes.Load() != 1 || len(grouped) != 12 {
			t.Fatal(changes.Load(), grouped)
		}
		fresh := 0
		for i := range 12 {
			trace := strings.Join(grouped[fmt.Sprint(i)], " ")
			if trace == ok {
				fresh++
			} else if trace != duplicate {
				t.Fatal(trace)
			}
		}
		if fresh != 1 {
			t.Fatal(fresh)
		}
	})
}
