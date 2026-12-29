package cache

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

type reservationStub struct {
	redis.Cmdable
	reply []any
}

func (r reservationStub) Eval(_ context.Context, _ string, _ []string, _ ...any) *redis.Cmd {
	return redis.NewCmdResult(r.reply, nil)
}

func TestM23RefreshInputs(t *testing.T) {
	s, err := New(reservationStub{reply: []any{"hit", ""}}, "test")
	if err != nil {
		t.Fatal(err)
	}
	load := func(context.Context) ([]byte, error) {
		t.Fatal("unexpected load")
		return nil, nil
	}
	ctx := t.Context()
	for _, window := range []time.Duration{-1, 0, time.Microsecond, time.Second, 2 * time.Second} {
		if _, err := s.RememberAhead(ctx, "k", time.Second, window, load); err == nil {
			t.Fatal("accepted window", window)
		}
	}
	if _, err := s.RememberAhead(ctx, "k", time.Second, time.Millisecond, nil); err == nil {
		t.Fatal("accepted nil loader")
	}
	if b, err := s.RememberAhead(ctx, "k", time.Second, time.Millisecond, load); err != nil || b == nil || len(b) != 0 {
		t.Fatal("empty hit", b, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.RememberAhead(canceled, "k", time.Second, time.Millisecond, load); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	bad, _ := New(reservationStub{}, "test")
	if _, err := bad.RememberAhead(ctx, "k", time.Second, time.Millisecond, load); err == nil {
		t.Fatal("accepted malformed reply")
	}
}

func TestM23RefreshRedis(t *testing.T) {
	if os.Getenv("M23_LIVE") != "1" {
		t.Skip("requires disposable Redis")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	ns := "refresh_" + rand.Text()
	client := func() (*Store, *redis.Client) {
		t.Helper()
		c := redis.NewClient(&redis.Options{Addr: "127.0.0.1:17379", Password: os.Getenv("M23_PASSWORD"), MaxRetries: -1, ContextTimeoutEnabled: true})
		t.Cleanup(func() { c.Close() })
		s, err := New(c, ns)
		if err != nil {
			t.Fatal(err)
		}
		return s, c
	}
	s, c := client()
	peer, _ := client()
	const key = "title"
	defer s.Delete(t.Context(), key)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	get := func(store *Store, fn func(context.Context) ([]byte, error)) ([]byte, error) {
		return store.RememberAhead(ctx, key, time.Minute, 30*time.Second, fn)
	}
	unexpected := func(context.Context) ([]byte, error) { return nil, errors.New("unexpected second loader") }
	value, err := get(s, func(context.Context) ([]byte, error) { return []byte{0, 1}, nil })
	check(err)
	if len(value) != 2 {
		t.Fatal(value)
	}
	if got, err := get(peer, unexpected); err != nil || string(got) != "\x00\x01" {
		t.Fatal(got, err)
	}
	old := func() { check(s.Set(ctx, key, []byte("old"), 20*time.Second)) }
	for _, op := range []string{"refresh", "invalidate", "overwrite"} {
		old()
		entered, resume := make(chan struct{}), make(chan struct{})
		done := make(chan error, 1)
		go func() {
			_, err := get(s, func(ctx context.Context) ([]byte, error) {
				close(entered)
				select {
				case <-resume:
					return []byte("loaded"), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			})
			done <- err
		}()
		select {
		case <-entered:
		case err := <-done:
			t.Fatal("no refresh", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		got, readErr := get(peer, unexpected)
		var writeErr error
		switch op {
		case "invalidate":
			writeErr = peer.Delete(ctx, key)
			if writeErr == nil {
				_, writeErr = peer.Remember(ctx, key, time.Minute, func(context.Context) ([]byte, error) { return []byte("new"), nil })
			}
		case "overwrite":
			writeErr = peer.Set(ctx, key, []byte("new"), time.Minute)
		}
		close(resume)
		err := <-done
		check(readErr)
		check(writeErr)
		if string(got) != "old" {
			t.Fatal(op, got)
		}
		want := "loaded"
		if op == "refresh" {
			check(err)
		} else {
			want = "new"
			if !errors.Is(err, ErrLost) {
				t.Fatal("late fill accepted", op, err)
			}
		}
		if b, err := get(peer, unexpected); err != nil || string(b) != want {
			t.Fatal(op, string(b), err)
		}
	}
	old()
	fail := errors.New("upstream")
	failed := func(context.Context) ([]byte, error) { return nil, fail }
	if b, err := get(s, failed); !errors.Is(err, fail) || string(b) != "old" {
		t.Fatal("missing fallback", b, err)
	}
	keys := s.keys(key)
	if ttl, err := c.PTTL(ctx, keys[0]).Result(); err != nil || ttl <= 0 || ttl > 20*time.Second {
		t.Fatal("TTL changed", ttl, err)
	}
	b, err := get(peer, func(ctx context.Context) ([]byte, error) {
		if err := c.PExpire(ctx, keys[0], time.Millisecond).Err(); err != nil {
			return nil, err
		}
		for {
			n, err := c.Exists(ctx, keys[0]).Result()
			if err != nil || n == 0 {
				return nil, errors.Join(fail, err)
			}
			time.Sleep(time.Millisecond)
		}
	})
	if !errors.Is(err, fail) || b != nil {
		t.Fatal("expired fallback", b, err)
	}
	if n, err := c.Exists(ctx, keys...).Result(); err != nil || n != 0 {
		t.Fatal("leaked value or lease", n, err)
	}
	t.Log("M23 refresh: shared hit, single loader, invalidation and overwrite fenced, failure kept TTL, expired value refused")
}
