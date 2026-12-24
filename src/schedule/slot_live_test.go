package schedule

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/queue"
	"github.com/redis/go-redis/v9"
)

func liveSlotClient(t *testing.T) *redis.Client {
	t.Helper()
	if os.Getenv("M12_REDIS") != "1" {
		t.Skip("requires isolated loopback Redis")
	}
	addr := os.Getenv("HF_M12_REDIS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:16379"
	}
	if host, _, err := net.SplitHostPort(addr); err != nil || !net.ParseIP(host).IsLoopback() {
		t.Fatal("expected a loopback Redis address")
	}
	r := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1, ContextTimeoutEnabled: true, DialTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second})
	t.Cleanup(func() { _ = r.Close() })
	if err := r.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	return r
}

func liveSlot(t *testing.T, ticks ...time.Time) (context.Context, Config) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	c := Config{Name: "billing", Rule: "* * * * * *", Redis: liveSlotClient(t), LeaseKey: "m12:billing:" + rand.Text(), TTL: 900 * time.Millisecond}
	keys := []string{c.LeaseKey}
	for _, tick := range ticks {
		keys = append(keys, slotKey(c.LeaseKey+":done", tick))
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		if err := c.Redis.Del(cleanup, keys...).Err(); err != nil {
			t.Error(err)
		}
	})
	return ctx, c
}

func slot(t *testing.T, c Config, action func(context.Context, time.Time) error) *SlotJob {
	t.Helper()
	j, err := NewSlotJob(c, time.Minute, action)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestLiveSlotCompetition(t *testing.T) {
	// Two different instants share the local 01:30 when New York falls back.
	first := time.Date(2023, 11, 5, 5, 30, 0, 0, time.UTC)
	second := first.Add(time.Hour)
	ctx, c := liveSlot(t, first, second)
	c.Rule, c.Zone = "30 1 * * *", "America/New_York"
	peer := c
	peer.Redis = liveSlotClient(t)
	var count atomic.Int64
	once := func(ctx context.Context, tick time.Time) error {
		count.Add(1)
		if tick.Location() != time.UTC || tick != first {
			return fmt.Errorf("incorrect tick %v", tick)
		}
		return nil
	}
	const replicas = 16
	ready := make(chan struct{})
	results := make(chan error, replicas)
	for i := range replicas {
		cfg := c
		if i%2 == 1 {
			cfg = peer
		}
		j := slot(t, cfg, once)
		go func() { <-ready; results <- j.RunAt(ctx, first) }()
	}
	close(ready)
	won := 0
	for range replicas {
		switch err := <-results; err {
		case nil:
			won++
		case ErrOverlap, ErrSlotDone:
		default:
			t.Fatal(err)
		}
	}
	if won != 1 || count.Load() != 1 {
		t.Fatal(won, count.Load())
	}
	stale := slot(t, peer, once)
	if err := stale.RunAt(ctx, first.In(stale.job.spec.Location)); !errors.Is(err, ErrSlotDone) || count.Load() != 1 {
		t.Fatal("duplicate", err, count.Load())
	}
	var next *SlotJob
	next = slot(t, c, func(work context.Context, tick time.Time) error {
		if tick != second {
			return fmt.Errorf("wrong second occurrence %v", tick)
		}
		if !errors.Is(next.RunAt(work, tick), ErrOverlap) {
			return errors.New("local overlap")
		}
		// A peer must still be excluded after the original lease deadline.
		time.Sleep(c.TTL + c.TTL/2)
		if err := stale.RunAt(ctx, tick); !errors.Is(err, ErrOverlap) {
			return fmt.Errorf("lease renewal lost: %v", err)
		}
		return nil
	})
	if err := next.RunAt(ctx, second); err != nil {
		t.Fatal(err)
	}
	if err := stale.RunAt(ctx, second); !errors.Is(err, ErrSlotDone) {
		t.Fatal(err)
	}
	t.Log("16 contenders, one callback; late duplicate suppressed; both 01:30 UTC offsets admitted; renewal excluded peer")
}

func TestLiveSlotFailure(t *testing.T) {
	tick := time.Unix(111, 0)
	ctx, c := liveSlot(t, tick)
	canceled, cancel := context.WithCancel(ctx)
	defer cancel()
	action := slot(t, c, func(context.Context, time.Time) error { cancel(); return nil })
	if err := action.RunAt(canceled, tick); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	crashed := slot(t, c, func(context.Context, time.Time) error { panic("handler interrupted") })
	if err := crashed.RunAt(ctx, tick); err == nil || errors.Is(err, ErrSlotDone) {
		t.Fatal(err)
	}
	uncertain := errors.New("publish confirmation missing")
	attempts := 0
	send := slotPublishFunc(func(ctx context.Context, m queue.Message) error {
		attempts++
		if m.ID != "billing:111" || m.Name != "invoice" || string(m.Payload) != `{"id":42}` {
			return errors.New("wire identity changed")
		}
		if attempts == 1 {
			return uncertain
		}
		return nil
	})
	publisher, err := NewSlotPublisher(c, time.Minute, send, "invoice", map[string]int{"id": 42})
	if err != nil {
		t.Fatal(err)
	}
	if err = publisher.RunAt(ctx, tick); !errors.Is(err, uncertain) {
		t.Fatal(err)
	}
	if err = publisher.RunAt(ctx, tick); err != nil {
		t.Fatal(err)
	}
	if err = publisher.RunAt(ctx, tick); !errors.Is(err, ErrSlotDone) || attempts != 2 {
		t.Fatal(err, attempts)
	}
	t.Log("cancellation, panic and failed publish left the slot retryable; repeated publish retained billing:111")
}

func TestLiveSlotOwnership(t *testing.T) {
	tick := time.Unix(112, 0)
	ctx, c := liveSlot(t, tick)
	successor := rand.Text()
	stale := slot(t, c, func(work context.Context, _ time.Time) error {
		return c.Redis.Set(work, c.LeaseKey, successor, time.Minute).Err()
	})
	if err := stale.RunAt(ctx, tick); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale commit: %v", err)
	}
	if token, err := c.Redis.Get(ctx, c.LeaseKey).Result(); err != nil || token != successor {
		t.Fatal("successor lost", err)
	}
	if exists, err := c.Redis.Exists(ctx, slotKey(c.LeaseKey+":done", tick)).Result(); err != nil || exists != 0 {
		t.Fatal("false completion", err)
	}
	if err := c.Redis.Del(ctx, c.LeaseKey).Err(); err != nil {
		t.Fatal(err)
	}
	retry := slot(t, c, func(context.Context, time.Time) error { return nil })
	if err := retry.RunAt(ctx, tick); err != nil {
		t.Fatal(err)
	}
	t.Log("stale owner neither marked the slot nor deleted the successor; retry succeeded")
}

func TestLiveSlotExpiry(t *testing.T) {
	tick := time.Unix(113, 0)
	ctx, c := liveSlot(t, tick)
	n := 0
	task, err := NewSlotJob(c, time.Second, func(context.Context, time.Time) error { n++; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err = task.RunAt(ctx, tick); err != nil {
		t.Fatal(err)
	}
	ttl, err := c.Redis.PTTL(ctx, slotKey(c.LeaseKey+":done", tick)).Result()
	if err != nil || ttl <= 0 || ttl > time.Second {
		t.Fatal("missing completion expiry", err, ttl)
	}
	time.Sleep(ttl + 50*time.Millisecond)
	if err = task.RunAt(ctx, tick); err != nil || n != 2 {
		t.Fatal(err, n)
	}
	t.Log("explicit backfill re-admitted after the completion marker expired")
}

// Run a real second scheduler process. Terminating the child in the action
// prevents its defers from releasing the lease or recording completion.
func TestLiveSlotProcess(t *testing.T) {
	ctx, c := liveSlot(t)
	if key := os.Getenv("M12_SLOT_CHILD"); key != "" {
		if !strings.HasPrefix(key, "m12:billing:") {
			t.Fatal("invalid test key")
		}
		c.LeaseKey = key
		runner := slot(t, c, func(work context.Context, tick time.Time) error {
			if tick.Location() != time.UTC || tick.Nanosecond() != 0 {
				return errors.New("expected UTC second")
			}
			fmt.Println(tick.Unix())
			<-work.Done()
			return context.Cause(work)
		})
		t.Fatal("child unexpectedly stopped", runner.Run(ctx))
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestLiveSlotProcess$")
	cmd.Env = append(os.Environ(), "M12_SLOT_CHILD="+c.LeaseKey)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	var sec int64
	if _, err = fmt.Fscan(stdout, &sec); err != nil || sec <= 0 {
		t.Fatal("child did not start its tick", err)
	}
	tick := time.Unix(sec, 0).UTC()
	defer func() {
		if e := c.Redis.Del(ctx, slotKey(c.LeaseKey+":done", tick)).Err(); e != nil {
			t.Error(e)
		}
	}()
	hits := 0
	peer := slot(t, c, func(_ context.Context, scheduled time.Time) error {
		if scheduled != tick {
			return errors.New("wrong recovered tick")
		}
		hits++
		return nil
	})
	if err = peer.RunAt(ctx, tick); !errors.Is(err, ErrOverlap) {
		t.Fatal("competing process was not excluded", err)
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err = cmd.Wait(); err == nil {
		t.Fatal("expected abrupt child exit")
	}
	for {
		err = peer.RunAt(ctx, tick)
		if !errors.Is(err, ErrOverlap) {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if err != nil || hits != 1 || !errors.Is(peer.RunAt(ctx, tick), ErrSlotDone) {
		t.Fatal("slot recovery", err, hits)
	}
	t.Log("peer excluded during child callback; after abrupt exit and lease expiry explicit backfill succeeded once")
}
