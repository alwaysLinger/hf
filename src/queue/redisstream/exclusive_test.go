package redisstream

import (
	"errors"
	"testing"

	"github.com/redis/go-redis/v9"
)

func TestM18ExclusiveOptIn(t *testing.T) {
	if _, err := NewExclusive(Config{}); err == nil {
		t.Fatal("missing configuration accepted")
	}
	cfg := Config{Client: &redis.Client{}, Stream: "s", Group: "g"}
	shared, err := New(cfg)
	if err != nil || shared.exclusive {
		t.Fatal(err)
	}
	exclusive, err := NewExclusive(cfg)
	if err != nil || !exclusive.exclusive {
		t.Fatal(err)
	}
}

func TestLiveExclusiveAck(t *testing.T) {
	c, stream := liveClient(t)
	ctx := t.Context()
	cfg := Config{Client: c, Stream: stream, Group: "g"}
	driver, err := NewExclusive(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	if err = c.XGroupCreateMkStream(ctx, stream, "g", "0").Err(); err != nil {
		t.Fatal(err)
	}
	try := func(want int64) {
		t.Helper()
		id, err := c.XAdd(ctx, &redis.XAddArgs{Stream: stream, Values: map[string]any{"message": "test"}}).Result()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "g", Consumer: "owner", Streams: []string{stream, ">"}, Count: 1, Block: -1}).Err(); err != nil {
			t.Fatal(err)
		}
		if err := driver.action(ctx, "stale", id, "ack"); !errors.Is(err, ErrLost) {
			t.Fatal("foreign ACK", err)
		}
		if n, err := c.XLen(ctx, stream).Result(); err != nil || n != 1 {
			t.Fatal("entry removed by stale ACK", n, err)
		}
		if err := driver.action(ctx, "owner", id, "ack"); err != nil {
			t.Fatal(err)
		}
		if n, err := c.XLen(ctx, stream).Result(); err != nil || n != want {
			t.Fatal("unexpected length after acknowledgment", n, err)
		}
		if out, err := c.XPending(ctx, stream, "g").Result(); err != nil || out.Count != 0 {
			t.Fatal(out, err)
		}
	}
	try(0)
	if err := c.XGroupCreate(ctx, stream, "fanout", "0").Err(); err != nil {
		t.Fatal(err)
	}
	try(1)
	t.Log("stale ACK fenced, exclusive ticket removed, second group retained its entry")
}
