package cache

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// Profile only allocations in the dial queue. Whole-process HeapObjects also
// counts HTTP buffers, sync.Pool entries and unrelated runtime allocations.
func dialQueueProfile() (allocated, live, bytes int64) {
	// runtime.MemProfile can lag the current heap by two GC cycles.
	runtime.GC()
	runtime.GC()
	n, _ := runtime.MemProfile(nil, true)
	for {
		records := make([]runtime.MemProfileRecord, n+64)
		var ok bool
		n, ok = runtime.MemProfile(records, true)
		if !ok {
			continue
		}
		for i := range records[:n] {
			r := &records[i]
			stack := runtime.CallersFrames(r.Stack())
			for {
				frame, more := stack.Next()
				if frame.Function == "github.com/redis/go-redis/v9/internal/pool.(*ConnPool).queuedNewConn" {
					allocated += r.AllocObjects
					live += r.InUseObjects()
					bytes += r.InUseBytes()
					break
				}
				if !more {
					break
				}
			}
		}
		return
	}
}

func TestCacheRefusedDialRetention(t *testing.T) {
	// Full allocation sampling must not affect other tests in this package.
	const child = "HF_TEST_DIAL_RETENTION"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCacheRefusedDialRetention$", "-test.memprofilerate=1")
		cmd.Env = append(os.Environ(), child+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("dial retention probe: %v\n%s", err, out)
		}
		for line := range strings.Lines(string(out)) {
			if strings.HasPrefix(line, "misses=") {
				t.Log(strings.TrimSpace(line))
			}
		}
		return
	}

	client := redis.NewClient(&redis.Options{
		PoolSize: 1, MaxRetries: -1, DialerRetries: 1, DialerRetryTimeout: time.Nanosecond,
		Dialer: func(context.Context, string, string) (net.Conn, error) {
			return nil, syscall.ECONNREFUSED
		},
	})
	defer client.Close()
	store, err := New(client, "retention")
	if err != nil {
		t.Fatal(err)
	}
	const batch = 512
	for round := 1; round <= 2; round++ {
		for i := 0; i < batch; i++ {
			if _, hit, err := store.Get(t.Context(), "key"); hit || !errors.Is(err, syscall.ECONNREFUSED) {
				t.Fatalf("unexpected cache response: hit=%v err=%v", hit, err)
			}
		}
		allocated, live, bytes := dialQueueProfile()
		stats := client.PoolStats()
		fmt.Printf("misses=%d allocated=%d live=%d bytes=%d\n", stats.Misses, allocated, live, bytes)
		if stats.Misses != uint32(round*batch) || stats.TotalConns != 0 || allocated < int64(round*batch) {
			t.Fatalf("dial queue not exercised: %+v", stats)
		}
		// A small constant allowance covers a dial goroutine returning its
		// result just before it exits. Completed requests must not pile up.
		if live > 64 {
			t.Errorf("retained %d dial queue objects after %d refused reads", live, round*batch)
		}
	}
	runtime.KeepAlive(client)
}
