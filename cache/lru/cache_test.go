package lru

import (
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func checkLocal(t *testing.T, c *Cache, key, want string, hit bool) {
	t.Helper()
	if got, ok := c.Get(key); ok != hit || string(got) != want {
		t.Fatalf("Get(%q) = (%q, %t), want (%q, %t)", key, got, ok, want, hit)
	}
}

func TestLocalLRUFixedTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, err := New(2, 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		c.Set("A", []byte("a"))
		c.Set("B", []byte("b"))
		time.Sleep(5 * time.Second)
		checkLocal(t, c, "A", "a", true)
		time.Sleep(time.Second)
		c.Set("C", []byte("c"))
		checkLocal(t, c, "B", "", false)
		time.Sleep(4*time.Second - time.Nanosecond)
		checkLocal(t, c, "A", "a", true)
		time.Sleep(time.Nanosecond)
		checkLocal(t, c, "A", "", false)
		checkLocal(t, c, "C", "c", true)
	})
}

func TestLocalOverwriteAndExpiredEviction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, err := New(2, 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		c.Set("A", []byte("old"))
		c.Set("B", []byte("b"))
		time.Sleep(5 * time.Second)
		c.Set("A", []byte("new"))
		time.Sleep(time.Second)
		c.Set("C", []byte("c"))
		checkLocal(t, c, "B", "", false)
		time.Sleep(4 * time.Second)
		checkLocal(t, c, "A", "new", true)
		time.Sleep(5 * time.Second)
		// A is most recently used but has expired. C still has one second left.
		c.Set("D", []byte("d"))
		checkLocal(t, c, "C", "c", true)
		checkLocal(t, c, "A", "", false)
		checkLocal(t, c, "D", "d", true)

		// Rewriting C must move its expiry behind D even when D stays hotter.
		time.Sleep(time.Second)
		c.Set("C", []byte("fresh"))
		checkLocal(t, c, "D", "d", true)
		time.Sleep(9 * time.Second)
		c.Set("E", []byte("e"))
		checkLocal(t, c, "C", "fresh", true)
		checkLocal(t, c, "D", "", false)
	})
}

func TestLocalBoundsAndOwnership(t *testing.T) {
	for _, n := range []int{-1, 0} {
		if _, err := New(n, time.Second); err == nil {
			t.Fatalf("accepted capacity %d", n)
		}
		if _, err := New(1, time.Duration(n)); err == nil {
			t.Fatalf("accepted TTL %d", n)
		}
	}
	c, err := New(1, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	c.Set("", nil)
	checkLocal(t, c, "", "", true)
	c.Set("empty", []byte{})
	checkLocal(t, c, "", "", false)
	checkLocal(t, c, "empty", "", true)
	b := []byte("value")
	c.Set("k", b)
	b[0] = 'X'
	got, hit := c.Get("k")
	if !hit || string(got) != "value" {
		t.Fatalf("Set retained input or lost value: %q, %t", got, hit)
	}
	got[0] = 'Y'
	checkLocal(t, c, "k", "value", true)
	c.Delete("k")
	c.Delete("k")
	checkLocal(t, c, "k", "", false)
}

func TestLocalMinimumTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, err := New(1, time.Nanosecond)
		if err != nil {
			t.Fatal(err)
		}
		c.Set("key", []byte("first"))
		checkLocal(t, c, "key", "first", true)
		time.Sleep(time.Nanosecond)
		checkLocal(t, c, "key", "", false)
	})
}

func TestLocalConcurrentBound(t *testing.T) {
	const capacity = 8
	c, err := New(capacity, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for worker := range 16 {
		wg.Go(func() {
			for i := range 500 {
				key := strconv.Itoa((worker + i) % (4 * capacity))
				c.Set(key, []byte(key))
				if got, hit := c.Get(key); hit && string(got) != key {
					t.Errorf("Get(%q) = %q", key, got)
				}
				if i%3 == 0 {
					c.Delete(key)
				}
				c.mu.Lock()
				n, used, written := len(c.entries), c.used.Len(), c.written.Len()
				c.mu.Unlock()
				if n > capacity || used != n || written != n {
					t.Errorf("inconsistent cache sizes: entries=%d, used=%d, written=%d", n, used, written)
					return
				}
			}
		})
	}
	wg.Wait()
}
