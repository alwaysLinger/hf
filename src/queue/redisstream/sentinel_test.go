package redisstream

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/queue"
	"github.com/redis/go-redis/v9"
)

func TestM23Sentinel(t *testing.T) {
	if os.Getenv("M23_SWITCH") != "1" {
		t.Skip("private Sentinel topology required")
	}
	password := os.Getenv("M23_PASSWORD")
	if len(password) < 32 {
		t.Fatal("missing private fixture password")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	await := func(label string, ready func() bool) {
		t.Helper()
		for !ready() {
			select {
			case <-ctx.Done():
				t.Fatal(label, ctx.Err())
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	direct := func(port string) *redis.Client {
		c := redis.NewClient(&redis.Options{Addr: "127.0.0.1:" + port, Password: password, Protocol: 2, MaxRetries: -1})
		t.Cleanup(func() { c.Close() })
		return c
	}
	old, replica, sentinel := direct("17379"), direct("17380"), direct("27379")
	client := redis.NewFailoverClient(&redis.FailoverOptions{
		MasterName: "m23", SentinelAddrs: []string{"127.0.0.1:27379"},
		Password: password, SentinelPassword: password, Protocol: 2, MaxRetries: -1,
	})
	defer client.Close()
	stream := "hf:receipt:" + rand.Text()
	cfg := Config{Client: client, Stream: stream, Group: "billing", Idle: 300 * time.Millisecond}
	d, err := NewExclusive(cfg)
	check(err)
	defer d.Close()
	atPort := func(port string) bool {
		info, err := client.Info(ctx, "server").Result()
		return err == nil && strings.Contains(info, "tcp_port:"+port+"\r\n")
	}
	await("initial primary", func() bool { return atPort("17379") })
	msg, err := queue.NewMessage("invoice-42", "invoice", 75)
	check(err)
	check(d.Publish(ctx, msg))
	abort := errors.New("consumer interrupted")
	if err := d.Consume(ctx, func(context.Context, queue.Message) error { return abort }); !errors.Is(err, abort) {
		t.Fatal(err)
	}
	pending := func(c *redis.Client) []redis.XPendingExt {
		rows, err := c.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: stream, Group: cfg.Group, Start: "-", End: "+", Count: 2}).Result()
		if err != nil {
			return nil
		}
		return rows
	}
	before := pending(old)
	if len(before) != 1 {
		t.Fatal(before)
	}
	p := before[0]
	await("replicated pending delivery", func() bool {
		rows := pending(replica)
		return len(rows) == 1 && rows[0].ID == p.ID && rows[0].Consumer == p.Consumer && rows[0].Idle >= cfg.Idle
	})
	await("expired original lease", func() bool {
		rows := pending(old)
		return len(rows) == 1 && rows[0].Idle >= cfg.Idle
	})
	for _, op := range []string{"renew", "ack"} {
		if err := d.action(ctx, p.Consumer, p.ID, op); !errors.Is(err, ErrLost) {
			t.Fatal("expired owner accepted before takeover", op, err)
		}
	}
	// Ask the private Sentinel to promote the replica. Wait for discovery
	// if its initial INFO sample preceded the replication handshake.
	await("Sentinel replica discovery", func() bool {
		err := sentinel.Do(ctx, "SENTINEL", "FAILOVER", "m23").Err()
		if err != nil && !redis.HasErrorPrefix(err, "NOGOODSLAVE") {
			t.Fatal(err)
		}
		return err == nil
	})
	await("client switched and old master demoted", func() bool {
		info, err := old.Info(ctx, "replication").Result()
		return err == nil && strings.Contains(info, "role:slave") && atPort("17380")
	})
	after := pending(client)
	if len(after) != 1 || after[0].ID != p.ID {
		t.Fatal("pending delivery missing after switch", after)
	}
	run, stop := context.WithCancel(ctx)
	defer stop()
	calls := 0
	err = d.Consume(run, func(work context.Context, got queue.Message) error {
		calls++
		if got.ID != msg.ID || !errors.Is(d.action(work, p.Consumer, p.ID, "ack"), ErrLost) {
			return errors.New("stale acknowledgment after takeover")
		}
		stop()
		return nil
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal(err, calls)
	}
	left, err := replica.XPending(ctx, stream, cfg.Group).Result()
	check(err)
	n, err := replica.XLen(ctx, stream).Result()
	check(err)
	if left.Count != 0 || n != 0 {
		t.Fatal("incomplete recovery", left, n)
	}
	check(client.Del(ctx, stream).Err())
	t.Log("M23 Sentinel: 17379 -> 17380, expired renewal and ACK refused, pending reclaimed, stale ACK refused, pending=0")
}
