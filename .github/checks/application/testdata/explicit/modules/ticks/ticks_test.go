package ticks

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"testing"
	"testing/synctest"
	"time"

	redisconfig "github.com/hyperf/hf/components/redis"
	"github.com/hyperf/hf/schedule"
	"github.com/redis/go-redis/v9"
)

func TestTicksStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The virtual clock starts an hour before the Shanghai trigger.
		job, err := billing(&redis.Client{}, "offline", func(context.Context, time.Time) error {
			return errors.New("unexpected tick")
		})
		if err != nil {
			t.Fatal(err)
		}

		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		done := make(chan error, 1)
		go func() { done <- job.Run(ctx) }()
		synctest.Wait()
		stop()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal("shutdown", err)
		}
	})
}

func TestTicksRedis(t *testing.T) {
	if os.Getenv("HF_EXAMPLES_REDIS") != "1" {
		t.Skip("requires an isolated Redis on 127.0.0.1:16379")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	rc := redis.NewClient(&redis.Options{Addr: "127.0.0.1:16379", MaxRetries: -1, ContextTimeoutEnabled: true})
	defer rc.Close()
	prefix := "test-" + rand.Text()
	cfg := &redisconfig.ClientOptions{Addr: rc.Options().Addr, Prefix: prefix}
	local := "2025-01-06T09:00:00+08:00"
	utc := time.Date(2025, 1, 6, 1, 0, 0, 0, time.UTC)
	key := prefix + ":ticks:billing"
	marker := fmt.Sprintf("%s:done:%d", key, utc.Unix())
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		if err := rc.Del(cleanup, key, marker).Err(); err != nil {
			t.Error(err)
		}
	}()

	// Hold the lease in one replica while another tries the same slot.
	entered := make(chan time.Time, 1)
	first, err := billing(rc, prefix, func(work context.Context, tick time.Time) error {
		entered <- tick
		<-work.Done()
		return work.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	child, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- first.RunAt(child, utc) }()
	select {
	case got := <-entered:
		_, busy := Run(ctx, []string{local}, rc, cfg)
		stop()
		err := <-done
		if got != utc || !errors.Is(busy, schedule.ErrOverlap) || !errors.Is(err, context.Canceled) {
			t.Fatalf("slot=%v peer=%v owner=%v", got, busy, err)
		}
	case err := <-done:
		t.Fatal("action did not start", err)
	}

	// A canceled run releases its lease without recording completion.
	if got, err := Run(ctx, []string{local}, rc, cfg); err != nil || got != "completed" {
		t.Fatal("retry", got, err)
	}
	if got, err := Run(ctx, []string{utc.Format(time.RFC3339)}, rc, cfg); err != nil || got != "already completed" {
		t.Fatal("duplicate", got, err)
	}
	if ttl, err := rc.PTTL(ctx, marker).Result(); err != nil || ttl <= 0 || ttl > 48*time.Hour {
		t.Fatal("completion retention", ttl, err)
	}
}
