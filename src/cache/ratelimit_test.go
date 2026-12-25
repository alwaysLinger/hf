package cache

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestBudgetBounds(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	defer client.Close()
	store, err := New(client, "budget")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []time.Duration{0, time.Nanosecond, time.Millisecond + 1, 90000 * time.Hour} {
		if _, err := store.RateLimit(1000000, d); err == nil {
			t.Fatal(d)
		}
	}
	admit, err := store.RateLimit(5, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admit(t.Context(), ""); !errors.Is(err, errKey) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := admit(ctx, "someone"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
