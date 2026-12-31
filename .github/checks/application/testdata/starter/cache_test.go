package main

import (
	"crypto/rand"
	"testing"
	"time"

	"example.org/probe/wired"
	"github.com/hyperf/hf/cache"
	"github.com/hyperf/hf/di"
)

func TestCacheStore(t *testing.T) {
	t.Setenv("HF_CFG__REDIS__ADDR", "127.0.0.1:16379")
	app, err := wired.Build()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	}()
	store, err := di.Get[*cache.Store](app.Container)
	if err != nil {
		t.Fatal(err)
	}
	ctx, key := t.Context(), rand.Text()
	if err := store.Set(ctx, key, []byte("tea"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := store.Get(ctx, key); err != nil || !ok || string(got) != "tea" {
		t.Fatalf("hit: %q %v %v", got, ok, err)
	}
	if err := store.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.Get(ctx, key); err != nil || ok {
		t.Fatalf("after delete: %v %v", ok, err)
	}
}
