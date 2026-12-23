package adapter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"g0e.local/core"
	"g0e.local/core/contract"
)

func TestHost(t *testing.T) { contract.Run(t, Bind) }

// boundary records actual transport callbacks on both endpoints and
// a direct, in-process consumer invocation of exactly the same action.
func boundary(t *testing.T, bind func(*core.App, func(context.Context) (context.Context, func())) http.Handler, expected string) {
	type marker struct{}
	var mu sync.Mutex
	var seen []string
	record := func(label string) { mu.Lock(); defer mu.Unlock(); seen = append(seen, label) }
	enter := func(c context.Context) (context.Context, func()) {
		record("before")
		return context.WithValue(c, marker{}, true), func() { record("after") }
	}
	action := func(c context.Context, in core.Input) (core.Result, error) {
		tag := "unmarked"
		if c.Value(marker{}) == true {
			tag = "marked"
		}
		record("action:" + in.ID + ":" + tag)
		return core.Result{ID: in.ID, Changed: true, Operation: "submit"}, nil
	}
	a := &core.App{Submit: action, Retry: action, Consume: action}
	h := bind(a, enter)
	if s, ok := h.(interface{ Shutdown() error }); ok {
		defer func() {
			if err := s.Shutdown(); err != nil {
				t.Error(err)
			}
		}()
	}
	for _, call := range []struct{ path, id string }{{"/v1/leads", "first"}, {"/v1/leads/retry", "second"}} {
		req := httptest.NewRequest(http.MethodPost, call.path, strings.NewReader(`{"id":"`+call.id+`"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("%s code %d, body %s", call.path, w.Code, w.Body.String())
		}
	}
	out, err := a.Consume(context.Background(), core.Input{ID: "third"})
	if err != nil || out.ID != "third" {
		t.Fatalf("consume %+v %v", out, err)
	}
	mu.Lock()
	defer mu.Unlock()
	trace := strings.Join(seen, ",")
	t.Log("transport trace", trace)
	if trace != expected {
		t.Fatal("wrong callback sequence")
	}
}
