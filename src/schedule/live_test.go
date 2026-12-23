package schedule_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/schedule"
	"github.com/redis/go-redis/v9"
)

func live(t *testing.T) (context.Context, schedule.Config) {
	t.Helper()
	if os.Getenv("M4B_LIVE") != "1" {
		t.Skip("set M4B_LIVE=1 to test the loopback Redis instance")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	t.Cleanup(cancel)
	r := redis.NewClient(&redis.Options{Addr: "127.0.0.1:16379", MaxRetries: -1, ContextTimeoutEnabled: true,
		DialTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second})
	key := "m4b:schedule:test:" + rand.Text()
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		if err := r.Del(cleanup, key).Err(); err != nil {
			t.Error(err)
		}
		_ = r.Close()
	})
	if err := r.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	return ctx, schedule.Config{Name: "invoice", Rule: "* * * * *", Redis: r, LeaseKey: key, TTL: 900 * time.Millisecond}
}

func TestRedisRenewExcludeAndRelease(t *testing.T) {
	ctx, c := live(t)
	var first string
	second := job(t, c, func(ctx context.Context) error {
		token, err := c.Redis.Get(ctx, c.LeaseKey).Result()
		if err != nil || token == "" || token == first {
			return fmt.Errorf("missing or reused token (%v)", err)
		}
		return nil
	})
	owner := job(t, c, func(ctx context.Context) error {
		var err error
		first, err = c.Redis.Get(ctx, c.LeaseKey).Result()
		if err != nil || first == "" {
			return fmt.Errorf("missing lease (%v)", err)
		}
		time.Sleep(c.TTL + c.TTL/2)
		held, err := c.Redis.Get(ctx, c.LeaseKey).Result()
		if err != nil || held != first {
			return fmt.Errorf("lease not extended (%v)", err)
		}
		if e := second.RunOnce(ctx); !errors.Is(e, schedule.ErrOverlap) {
			return fmt.Errorf("contender: %v", e)
		}
		return nil
	})
	if err := owner.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := second.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Redis.Get(ctx, c.LeaseKey).Err(); !errors.Is(err, redis.Nil) {
		t.Fatalf("lease survived: %v", err)
	}
	t.Logf("held across %v with TTL %v, contender excluded, token rotated, released", c.TTL+c.TTL/2, c.TTL)
}

func TestRedisLossProtectsSuccessor(t *testing.T) {
	ctx, c := live(t)
	successor := rand.Text()
	var observed error
	j := job(t, c, func(ctx context.Context) error {
		// Controlled takeover on the isolated key; no service pause or DB flush.
		if err := c.Redis.Set(ctx, c.LeaseKey, successor, 15*time.Second).Err(); err != nil {
			return err
		}
		<-ctx.Done()
		observed = context.Cause(ctx)
		return ctx.Err()
	})
	err := j.RunOnce(ctx)
	if !errors.Is(err, schedule.ErrLeaseLost) || !errors.Is(observed, schedule.ErrLeaseLost) {
		t.Fatalf("owner cancellation=%v, returned=%v", observed, err)
	}
	got, err := c.Redis.Get(ctx, c.LeaseKey).Result()
	if err != nil || got != successor {
		t.Fatalf("successor changed: %v", err)
	}
	if ttl, err := c.Redis.PTTL(ctx, c.LeaseKey).Result(); err != nil || ttl <= c.TTL {
		t.Fatalf("successor TTL changed: %v %v", ttl, err)
	}
	t.Log("lease loss canceled action, stale renewal and release preserved successor and TTL")
}

func TestRedisCancelAndPanicRelease(t *testing.T) {
	parent, c := live(t)
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	for _, fault := range []bool{false, true} {
		j := job(t, c, func(context.Context) error {
			if fault {
				panic("fault")
			}
			cancel()
			return nil
		})
		var e error
		if fault {
			e = j.RunOnce(parent)
		} else {
			e = j.RunOnce(ctx)
		}
		if e == nil || (!fault && !errors.Is(e, context.Canceled)) || errors.Is(e, schedule.ErrLeaseLost) {
			t.Fatal(e)
		}
		if e = c.Redis.Get(parent, c.LeaseKey).Err(); !errors.Is(e, redis.Nil) {
			t.Fatalf("lease survived: %v", e)
		}
	}
}

// Delay a renewal in the test client even if its RPC context expires. This
// gives the local watchdog a stronger test than a fast connection failure.
type stalledRenewal struct {
	entered atomic.Bool
	unblock chan struct{}
}

func (h *stalledRenewal) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *stalledRenewal) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *stalledRenewal) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "evalsha" && h.entered.CompareAndSwap(false, true) {
			<-h.unblock
		}
		return next(ctx, cmd)
	}
}
func TestRedisStalledRenewalCancelsWork(t *testing.T) {
	parent, c := live(t)
	h := &stalledRenewal{unblock: make(chan struct{})}
	c.Redis.AddHook(h)
	var observed error
	j := job(t, c, func(ctx context.Context) error {
		<-ctx.Done()
		observed = context.Cause(ctx)
		close(h.unblock)
		return ctx.Err()
	})
	err := j.RunOnce(parent)
	if !h.entered.Load() || !errors.Is(err, schedule.ErrLeaseLost) || !errors.Is(observed, schedule.ErrLeaseLost) {
		t.Fatalf("renewal stalled=%v, cancellation=%v, returned=%v", h.entered.Load(), observed, err)
	}
	t.Log("test client held first renewal until local deadline canceled action")
}
