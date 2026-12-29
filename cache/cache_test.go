package cache

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

type readOnly struct {
	redis.Cmdable
	result *redis.StringCmd
}

func (r readOnly) Get(context.Context, string) *redis.StringCmd { return r.result }

func TestCacheBoundaries(t *testing.T) {
	ctx := t.Context()
	failed := errors.New("backend")
	for _, tc := range []struct {
		in   error
		hit  bool
		want error
	}{{redis.Nil, false, nil}, {nil, true, nil}, {failed, false, failed}} {
		s, err := New(readOnly{result: redis.NewStringResult("", tc.in)}, "test")
		if err != nil {
			t.Fatal(err)
		}
		if _, hit, e := s.Get(ctx, "key"); hit != tc.hit || !errors.Is(e, tc.want) {
			t.Fatal(hit, e)
		}
		if tc.in != redis.Nil {
			_, e := s.Remember(ctx, "key", time.Second, func(context.Context) ([]byte, error) { t.Fatal("unexpected load"); return nil, nil })
			if !errors.Is(e, tc.want) {
				t.Fatal(e)
			}
		}
	}
	if _, err := New(readOnly{}, "bad:name"); err == nil {
		t.Fatal("namespace accepted")
	}
	c, _ := New(readOnly{}, "ok")
	if _, err := c.Acquire(ctx, "x", time.Microsecond); err == nil {
		t.Fatal("sub-millisecond lease accepted")
	}
	if c.Set(ctx, "", nil, time.Second) == nil || c.Set(ctx, "x", nil, 0) == nil || c.Delete(ctx, "") == nil {
		t.Fatal("invalid input accepted")
	}
	expired, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.Remember(expired, "x", time.Second, func(context.Context) ([]byte, error) { return nil, nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestLiveCacheLeaseAndFill(t *testing.T) {
	if os.Getenv("M8_LIVE") != "1" {
		t.Skip("Redis required")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	opt := &redis.Options{Addr: "127.0.0.1:16379", MaxRetries: -1, ContextTimeoutEnabled: true}
	a, b := redis.NewClient(opt), redis.NewClient(opt)
	defer a.Close()
	defer b.Close()
	ns := "m8_" + rand.Text()
	c, _ := New(a, ns)
	other, _ := New(b, ns)
	separate, _ := New(b, ns+"_2")
	for _, k := range []string{"empty", "fan", "late", "failed", "ttl"} {
		defer c.Delete(ctx, k)
	}
	if err := c.Set(ctx, "empty", []byte{}, time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, hit, err := separate.Get(ctx, "empty"); hit || err != nil {
		t.Fatal(hit, err)
	}
	if v, hit, err := other.Get(ctx, "empty"); !hit || len(v) != 0 || err != nil {
		t.Fatal(hit, err)
	}
	if err := c.Set(ctx, "ttl", []byte("x"), 60*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	old, err := c.Acquire(ctx, "empty", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = other.Acquire(ctx, "empty", time.Second); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	defer a.Del(ctx, old.key)
	if err = old.Renew(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	if remaining, e := b.PTTL(ctx, old.key).Result(); e != nil || remaining < 30*time.Second {
		t.Fatal("renewal did not extend the lease", remaining, e)
	}
	if err = old.Renew(ctx, 80*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	var next *Lock
	for {
		next, err = other.Acquire(ctx, "empty", time.Minute)
		if !errors.Is(err, ErrBusy) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(old.Renew(ctx, time.Minute), ErrLost) || !errors.Is(old.Release(ctx), ErrLost) {
		t.Fatal("stale owner accepted")
	}
	if err = next.Release(ctx); err != nil {
		t.Fatal(err)
	}
	if _, hit, err := other.Get(ctx, "ttl"); hit || err != nil {
		t.Fatal(hit, err)
	}
	t.Log("namespace and empty hit verified; TTL expired; lease renewed, taken over, stale renewal and release refused")
	var calls atomic.Int32
	var wg sync.WaitGroup
	for i := range 24 {
		store := []*Store{c, other}[i%2]
		wg.Go(func() {
			v, e := store.Remember(ctx, "fan", time.Minute, func(context.Context) ([]byte, error) {
				calls.Add(1)
				time.Sleep(40 * time.Millisecond)
				return []byte{0, 1}, nil
			})
			if e != nil || string(v) != "\x00\x01" {
				t.Errorf("load: %v %v", v, e)
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
	for _, op := range []string{"delete", "set"} {
		_, err = c.Remember(ctx, "late", time.Minute, func(context.Context) ([]byte, error) {
			if op == "set" {
				return []byte("old"), other.Set(ctx, "late", []byte("new"), time.Minute)
			}
			return []byte("old"), other.Delete(ctx, "late")
		})
		if !errors.Is(err, ErrLost) {
			t.Fatal(err)
		}
		v, hit, e := c.Get(ctx, "late")
		if e != nil || hit != (op == "set") || hit && string(v) != "new" {
			t.Fatal(hit, v, e)
		}
	}
	failure := errors.New("upstream")
	_, err = c.Remember(ctx, "failed", time.Minute, func(context.Context) ([]byte, error) { return nil, failure })
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if _, err = other.Remember(ctx, "failed", time.Minute, func(context.Context) ([]byte, error) { return []byte("ok"), nil }); err != nil {
		t.Fatal(err)
	}
	t.Log("24 concurrent readers, two clients, one load; stale fills rejected on delete and set; failed load retried")
}
