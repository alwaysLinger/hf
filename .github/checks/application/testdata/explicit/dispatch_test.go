package main

import (
	"context"
	"errors"
	"testing"

	"example.org/demo/modules/dispatch"
	"example.org/demo/wired"
	"github.com/hyperf/hf/di"
	"github.com/hyperf/hf/hftest"
	"github.com/hyperf/hf/hftest/fake"
	"github.com/hyperf/hf/queue"
)

func TestDispatch(t *testing.T) {
	t.Setenv("HF_ENV", "test")
	t.Setenv("HF_CONFIG_DIR", "config")
	app := hftest.New(t, wired.Build).App()
	reg, err := di.Get[*queue.Registry](app.Container)
	if err != nil {
		t.Fatal(err)
	}
	idx, err := di.Get[*dispatch.Index](app.Container)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := queue.NewWorker(reg, queue.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	const key = "tenant-7:sku-42:rev-3"
	original := dispatch.Change{Title: "茶"}
	p := fake.NewPublisher(nil, nil)
	if err := dispatch.Submit(ctx, p, key, original); err != nil {
		t.Fatal(err)
	}
	if _, ok := idx.Lookup(key); ok {
		t.Fatal("publish ran the handler synchronously")
	}
	if err := dispatch.Submit(ctx, p, key, dispatch.Change{Title: "咖啡"}); err != nil {
		t.Fatal(err)
	}
	messages := p.Published()
	if len(messages) != 2 || messages[0].ID != key {
		t.Fatal(messages)
	}
	for range 2 {
		if err := worker.Handle(ctx, messages[0]); err != nil {
			t.Fatal(err)
		}
	}
	if err := worker.Handle(ctx, messages[1]); !errors.Is(err, queue.ErrPermanent) {
		t.Fatalf("conflicting delivery: %v", err)
	}
	if row, ok := idx.Lookup(key); !ok || row != original {
		t.Fatal(row, ok)
	}

	// A deliberately miswired consumer tries to republish its own job.
	var bad queue.Registry
	if err := bad.Handle(messages[0].Name, func(ctx context.Context, m queue.Message) error {
		return dispatch.Submit(ctx, p, m.ID, original)
	}); err != nil {
		t.Fatal(err)
	}
	loop, err := queue.NewWorker(&bad, queue.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	if err := loop.Handle(ctx, messages[0]); !errors.Is(err, dispatch.ErrRecursive) {
		t.Fatalf("recursion was not stopped: %v", err)
	}
	if err := p.Verify(); err != nil || len(p.Attempts()) != 2 {
		t.Fatal("unexpected republication", err)
	}
}
