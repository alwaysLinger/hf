package cacheonly

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/cache"
	"github.com/redis/go-redis/v9"
)

type titleReader func(context.Context, Catalog, string, string) ([]byte, error)

func TestCachedTitle(t *testing.T) {
	if os.Getenv("HF_EXAMPLES_REDIS") != "1" {
		t.Skip("requires a dedicated Redis on 127.0.0.1:16379")
	}
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:16379", MaxRetries: -1, ContextTimeoutEnabled: true})
	defer client.Close()
	for _, mode := range []struct {
		name string
		read titleReader
	}{{"explicit", ExplicitTitle}, {"woven", Title}} {
		t.Run(mode.name, func(t *testing.T) {
			testResults(t, client, mode.read)
			t.Run("tenant", func(t *testing.T) {
				ctx, c := testCatalog(t, client)
				c.Load = func(_ context.Context, tenant, sku string) ([]byte, error) {
					return []byte(tenant + "/" + sku), nil
				}
				for _, pair := range [][2]string{{"a", "42"}, {"b", "42"}, {"a", "43"}, {"a", "42"}} {
					tenant, sku := pair[0], pair[1]
					got, err := mode.read(ctx, c, tenant, sku)
					if err != nil || string(got) != tenant+"/"+sku {
						t.Fatalf("read %s/%s = %q, %v", tenant, sku, got, err)
					}
				}
			})
			t.Run("invalidate", func(t *testing.T) {
				ctx, c := testCatalog(t, client)
				title := "old"
				c.Load = func(context.Context, string, string) ([]byte, error) { return []byte(title), nil }
				for i, want := range []string{"old", "old", "new"} {
					if i == 2 {
						if err := c.Invalidate(ctx, "a", "42"); err != nil {
							t.Fatal(err)
						}
					}
					got, err := mode.read(ctx, c, "a", "42")
					if err != nil || string(got) != want {
						t.Fatalf("read %d = %q, %v, want %q", i, got, err, want)
					}
					title = "new"
				}
			})
			t.Run("concurrent", func(t *testing.T) { testConcurrent(t, client, mode.read) })
		})
	}
}

func testResults(t *testing.T, client redis.Cmdable, read titleReader) {
	for _, tc := range []struct {
		name, value string
		firstErr    error
		loads       int
	}{
		{"empty", "", nil, 1},
		{"error", "fresh", errors.New("catalog offline"), 2},
		{"canceled", "fresh", context.Canceled, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, c := testCatalog(t, client)
			first, cancel := context.WithCancel(ctx)
			defer cancel()
			calls := 0
			c.Load = func(context.Context, string, string) ([]byte, error) {
				calls++
				if calls == 1 && tc.firstErr == context.Canceled {
					cancel() // A late successful result must not populate the cache.
					return []byte("late"), nil
				}
				if calls == 1 && tc.firstErr != nil {
					return nil, tc.firstErr
				}
				return []byte(tc.value), nil
			}
			for i, request := range []context.Context{first, ctx, ctx} {
				got, err := read(request, c, "a", "42")
				if i == 0 && tc.firstErr != nil {
					if !errors.Is(err, tc.firstErr) || got != nil {
						t.Fatalf("first load = %q, %v", got, err)
					}
				} else if err != nil || string(got) != tc.value {
					t.Fatalf("read %d = %q, %v", i, got, err)
				}
			}
			if calls != tc.loads {
				t.Fatalf("loads = %d, want %d", calls, tc.loads)
			}
		})
	}
}

func testConcurrent(t *testing.T, client redis.Cmdable, read titleReader) {
	const readers = 8
	barrier := &missBarrier{Cmdable: client, ready: make(chan struct{})}
	barrier.waiting.Store(readers)
	var calls atomic.Int32
	ctx, c := testCatalog(t, barrier)
	c.Load = func(context.Context, string, string) ([]byte, error) {
		calls.Add(1)
		return []byte("shared"), nil
	}
	var group sync.WaitGroup
	for range readers {
		group.Go(func() {
			got, err := read(ctx, c, "a", "42")
			if err != nil || string(got) != "shared" {
				t.Errorf("concurrent read = %q, %v", got, err)
			}
		})
	}
	group.Wait()
	if calls.Load() != 1 {
		t.Fatalf("loads = %d, want 1", calls.Load())
	}
}

func testCatalog(t *testing.T, client redis.Cmdable) (context.Context, Catalog) {
	t.Helper()
	store, err := cache.New(client, "titles_"+rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		for _, key := range []string{titleKey("a", "42"), titleKey("a", "43"), titleKey("b", "42")} {
			if err := store.Delete(ctx, key); err != nil {
				t.Error(err)
			}
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx, Catalog{Store: store}
}

// Hold the real Redis misses until every reader has seen an empty key.
type missBarrier struct {
	redis.Cmdable
	waiting atomic.Int32
	ready   chan struct{}
}

func (b *missBarrier) Get(ctx context.Context, key string) *redis.StringCmd {
	result := b.Cmdable.Get(ctx, key)
	if errors.Is(result.Err(), redis.Nil) {
		if b.waiting.Add(-1) == 0 {
			close(b.ready)
		}
		select {
		case <-b.ready:
		case <-ctx.Done():
		}
	}
	return result
}
