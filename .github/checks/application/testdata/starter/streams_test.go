package main

import (
	"context"
	"crypto/rand"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"example.org/probe/wired"
	"github.com/hyperf/hf/di"
	"github.com/hyperf/hf/queue"
	"github.com/redis/go-redis/v9"
)

func TestStreamCommands(t *testing.T) {
	prefix := "probe_" + rand.Text()
	t.Setenv("HF_CFG__REDIS__ADDR", "127.0.0.1:16379")
	t.Setenv("HF_CFG__REDIS__PREFIX", prefix)
	app, err := wired.Build()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	}()
	rc, err := di.Get[*redis.Client](app.Container)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := di.Get[*queue.Registry](app.Container)
	if err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	err = registry.Handle("probe", func(_ context.Context, m queue.Message) error {
		if m.ID != "42" || string(m.Payload) != `"tea"` {
			return queue.Permanent(errors.New("wrong delivery"))
		}
		if attempts.Add(1) == 1 {
			return errors.New("retry once")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := prefix + ":registry|stream"
	defer rc.Del(t.Context(), stream)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if got, err := app.Call(ctx, "jobs publish", `{"id":"42","name":"probe","payload":"tea"}`); got != "published" || err != nil {
		t.Fatal(got, err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := app.Call(ctx, "jobs work")
		done <- err
	}()
	// XPENDING can also be empty before the first read. Require both
	// attempts and the retained entry before checking the receipt.
	for ctx.Err() == nil {
		if attempts.Load() == 2 {
			pending, err := rc.XPending(ctx, stream, "registry").Result()
			if err == nil && pending.Count == 0 && rc.XLen(ctx, stream).Val() == 1 {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ctx.Err() != nil {
		t.Errorf("missing retry or ACK, attempts=%d", attempts.Load())
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not stop on cancellation")
	}
}
