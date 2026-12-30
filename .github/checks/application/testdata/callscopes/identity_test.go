package main

import (
	"fmt"
	"net/http/httptest"
	"sync"
	"testing"

	"example.org/demo/modules/identity"
	"example.org/demo/wired"
	"github.com/hyperf/hf/di"
	"github.com/hyperf/hf/kernel"
	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/rpc"
)

func TestCallScopes(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	app, err := wired.Build()
	must(err)
	defer func() { must(app.Close()) }()
	counts, err := di.Get[*identity.Counts](app.Container)
	must(err)
	server, err := di.Get[*rpc.Server](app.Container)
	must(err)
	reg, err := di.Get[*queue.Registry](app.Container)
	must(err)
	worker, err := queue.NewWorker(reg, queue.Policy{})
	must(err)
	ctx := t.Context()
	calls := map[string]func(int) error{
		"command": func(_ int) error { _, err := app.Call(ctx, "identify"); return err },
		"http": func(_ int) error {
			w := httptest.NewRecorder()
			app.HTTP.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", "/identify", nil))
			if w.Code != 200 || w.Body.String() != "ok" {
				return fmt.Errorf("HTTP %d %q", w.Code, w.Body.String())
			}
			return nil
		},
		"rpc": func(_ int) error {
			r := server.Dispatch(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"/identify","params":{"text":"ok"}}`))
			if r.Failure != nil || string(r.Result) != `{"text":"ok"}` {
				return fmt.Errorf("RPC %s %v", r.Result, r.Failure)
			}
			return nil
		},
		"job": func(i int) error {
			m, err := queue.NewMessage(fmt.Sprintf("id-%d", i), "identify", identity.Message{Text: "ok"})
			if err != nil {
				return err
			}
			return worker.Handle(ctx, m)
		},
	}
	var wg sync.WaitGroup
	const parallel = 8
	for name, call := range calls {
		for i := range 2 {
			must(call(i))
		}
		t.Log(name, "sequential calls passed")
	}
	start := make(chan struct{})
	for name, call := range calls {
		for i := range parallel {
			wg.Go(func() {
				<-start
				if err := call(i + 2); err != nil {
					t.Errorf("%s: %v", name, err)
				}
			})
		}
	}
	close(start)
	wg.Wait()
	want := int64(len(calls) * (2 + parallel))
	if counts.Created.Load() != want || counts.Released.Load() != want {
		t.Fatalf("created %d released %d, want %d each", counts.Created.Load(), counts.Released.Load(), want)
	}
	v := new(identity.Visit)
	must(kernel.Publish(ctx, app.Bus, v))
	if counts.Early == nil || v.Hits != 1 {
		t.Fatalf("constructor error %v, listener count %d", counts.Early, v.Hits)
	}
}
