package redisstream

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/queue"
	"github.com/redis/go-redis/v9"
)

func TestMissingConfig(t *testing.T) {
	if _, e := New(Config{}); e == nil {
		t.Fatal("empty config")
	}
}

func liveClient(t *testing.T) (*redis.Client, string) {
	t.Helper()
	if os.Getenv("M4B_LIVE") != "1" {
		t.Skip("requires Redis")
	}
	port := os.Getenv("M4B_REDIS_TEST_PORT")
	if port == "" {
		port = "16379"
	}
	c := redis.NewClient(&redis.Options{Addr: "127.0.0.1:" + port, MaxRetries: -1})
	t.Cleanup(func() { c.Close() })
	key := fmt.Sprint("hf:test:", time.Now().UnixNano())
	t.Cleanup(func() { c.Del(context.Background(), key) })
	return c, key
}

func TestRecoveryAndFence(t *testing.T) {
	c, key := liveClient(t)
	ctx, stop := context.WithTimeout(context.Background(), 8*time.Second)
	defer stop()
	d, err := New(Config{Client: c, Stream: key, Group: "group", Idle: 250 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := queue.NewMessage("1", "notice", 1)
	if e := d.Publish(ctx, m); e != nil {
		t.Fatal(e)
	}
	fail := errors.New("uncommitted")
	if e := d.Consume(ctx, func(_ context.Context, _ queue.Message) error { return fail }); !errors.Is(e, fail) {
		t.Fatal(e)
	}
	pending, err := c.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: key, Group: "group", Start: "-", End: "+", Count: 1}).Result()
	if err != nil || len(pending) != 1 {
		t.Fatal(err, pending)
	}
	p := pending[0]
	called := make(chan struct{})
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- d.Consume(child, func(ctx context.Context, got queue.Message) error {
			if got.ID != m.ID {
				return errors.New("wrong id")
			}
			if !errors.Is(d.action(ctx, p.Consumer, p.ID, "ack"), ErrLost) {
				return errors.New("old ack accepted")
			}
			close(called)
			return nil
		})
	}()
	select {
	case <-called:
	case err := <-result:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for {
		v, e := c.XPending(ctx, key, "group").Result()
		if e != nil {
			t.Fatal(e)
		}
		if v.Count == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err = <-result; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	d.Close()
	if !errors.Is(d.Publish(ctx, m), queue.ErrClosed) {
		t.Fatal("published after close")
	}
}

func TestCancelledDelivery(t *testing.T) {
	d := &Driver{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := d.deliver(ctx, "consumer", redis.XMessage{}, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("started a canceled delivery", err)
	}
}

func TestCommitDuringShutdown(t *testing.T) {
	c, key := liveClient(t)
	d, err := New(Config{Client: c, Stream: key, Group: "group", Idle: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	msg, _ := queue.NewMessage("1", "notice", 1)
	if err = d.Publish(ctx, msg); err != nil {
		t.Fatal(err)
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	err = d.Consume(child, func(context.Context, queue.Message) error { cancel(); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	p, e := c.XPending(ctx, key, "group").Result()
	if e != nil || p.Count != 0 {
		t.Fatalf("expected ACK after commit: %+v %v", p, e)
	}
	t.Log("commit racing cancellation: pending=0")
}

// stallClient models a stalled socket which does not respect the command
// deadline. All other operations run against the real Redis instance.
type stallClient struct {
	redis.UniversalClient
	armed   atomic.Bool
	entered chan struct{}
	resume  chan struct{}
}

func (s *stallClient) EvalSha(ctx context.Context, sha string, keys []string, args ...any) *redis.Cmd {
	if len(args) == 4 && args[3] == "renew" && s.armed.CompareAndSwap(true, false) {
		close(s.entered)
		<-s.resume
	}
	return s.UniversalClient.EvalSha(ctx, sha, keys, args...)
}

func TestBlockedRenewalCancelsHandler(t *testing.T) {
	c, key := liveClient(t)
	stalled := &stallClient{UniversalClient: c, entered: make(chan struct{}), resume: make(chan struct{})}
	d, err := New(Config{Client: stalled, Stream: key, Group: "group", Idle: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, stop := context.WithTimeout(t.Context(), 4*time.Second)
	defer stop()
	msg, _ := queue.NewMessage("2", "notice", 2)
	if err = d.Publish(ctx, msg); err != nil {
		t.Fatal(err)
	}
	var cause error
	err = d.Consume(ctx, func(work context.Context, _ queue.Message) error {
		stalled.armed.Store(true)
		<-work.Done()
		cause = context.Cause(work)
		close(stalled.resume)
		// Even an erroneous success must never ACK a lost lease.
		return nil
	})
	select {
	case <-stalled.entered:
	default:
		t.Fatal("renewal was not intercepted")
	}
	if !errors.Is(cause, ErrLost) || !errors.Is(err, ErrLost) {
		t.Fatal("lost lease not observed", cause, err)
	}
	p, e := c.XPending(ctx, key, "group").Result()
	if e != nil || p.Count != 1 {
		t.Fatalf("expected unacknowledged delivery: %+v %v", p, e)
	}
	t.Log("stalled renewal: handler canceled before socket resumed, pending=1")
}
