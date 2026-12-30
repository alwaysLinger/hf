package redisstream

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/hyperf/hf/queue"
	"github.com/redis/go-redis/v9"
)

func TestLiveExclusiveConsumerExit(t *testing.T) {
	c, stream := liveClient(t)
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	d, err := NewExclusiveWithCleanup(Config{Client: c, Stream: stream, Group: "g", Idle: 500 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	m, _ := queue.NewMessage("one", "notice", 1)
	if err := d.Publish(ctx, m); err != nil {
		t.Fatal(err)
	}
	uncommitted := errors.New("uncommitted")
	if err := d.Consume(ctx, func(context.Context, queue.Message) error { return uncommitted }); !errors.Is(err, uncommitted) {
		t.Fatal(err)
	}
	pending, err := c.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: stream, Group: "g", Start: "-", End: "+", Count: 1}).Result()
	if err != nil || len(pending) != 1 {
		t.Fatal(pending, err)
	}
	// The first consumer cannot retire with a pending delivery. Its successor
	// may only retire itself, even after it reclaims the abandoned message.
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	calls := 0
	err = d.Consume(run, func(_ context.Context, got queue.Message) error {
		if got.ID != m.ID {
			return errors.New("wrong delivery")
		}
		calls++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal(calls, err)
	}
	consumers, err := c.XInfoConsumers(ctx, stream, "g").Result()
	if err != nil || len(consumers) != 1 || consumers[0].Name != pending[0].Consumer || consumers[0].Pending != 0 {
		t.Fatal(consumers, err)
	}
	if n, err := c.XLen(ctx, stream).Result(); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

// The dedicated Redis fixture needs permission to create one temporary,
// stream-scoped user. This client can acknowledge but cannot delete.
func TestLiveExclusiveAckWithoutDelete(t *testing.T) {
	c, stream := liveClient(t)
	ctx := t.Context()
	name, pass := rand.Text(), rand.Text()
	if err := c.ACLSetUser(ctx, name, "on", ">"+pass, "~"+stream, "+eval", "+evalsha", "+xinfo", "+xpending", "+xack").Err(); err != nil {
		t.Fatal("create temporary Redis test user", err)
	}
	defer func() {
		if err := c.ACLDelUser(ctx, name).Err(); err != nil {
			t.Error(err)
		}
	}()
	restricted := redis.NewClient(&redis.Options{Addr: c.Options().Addr, Username: name, Password: pass, MaxRetries: -1, DisableIdentity: true})
	defer restricted.Close()
	d, err := NewExclusive(Config{Client: restricted, Stream: stream, Group: "g"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := c.XGroupCreateMkStream(ctx, stream, "g", "0").Err(); err != nil {
		t.Fatal(err)
	}
	const id = "0-1"
	if err := c.XAdd(ctx, &redis.XAddArgs{Stream: stream, ID: id, Values: map[string]any{"message": "test"}}).Err(); err != nil {
		t.Fatal(err)
	}
	if n, err := c.XDel(ctx, stream, "0-0").Result(); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	read := func(group string) {
		t.Helper()
		result, err := c.XReadGroup(ctx, &redis.XReadGroupArgs{Group: group, Consumer: "owner", Streams: []string{stream, ">"}, Count: 1, Block: -1}).Result()
		if err != nil || len(result) != 1 || len(result[0].Messages) != 1 || result[0].Messages[0].ID != id {
			t.Fatal(result, err)
		}
	}
	read("g")
	if err := d.action(ctx, "owner", id, "ack"); err == nil {
		t.Fatal("accepted unauthorized delete")
	}
	if p, err := c.XPending(ctx, stream, "g").Result(); err != nil || p.Count != 1 {
		t.Fatal("permission error lost pending ticket", p, err)
	}
	if err := c.XGroupCreate(ctx, stream, "slow", "0").Err(); err != nil {
		t.Fatal(err)
	}
	if err := d.action(ctx, "owner", id, "ack"); err != nil {
		t.Fatal("shared stream must not require XDEL", err)
	}
	if p, err := c.XPending(ctx, stream, "g").Result(); err != nil || p.Count != 0 {
		t.Fatal(p, err)
	}
	read("slow")
}
