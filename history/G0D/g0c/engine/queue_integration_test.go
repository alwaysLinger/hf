package engine

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"example.org/hgc/domain"
)

func queueWorker(t *testing.T, ctx context.Context) Worker {
	t.Helper()
	c, err := ConfigEnv()
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	return Worker{Store: s, Sink: SQLSink{s}, Lease: 30 * time.Second}
}

func requireQueueIntegration(t *testing.T) {
	t.Helper()
	if os.Getenv("HGC_INTEGRATION") != "1" {
		t.Skip("requires HGC_INTEGRATION=1 and a migrated MySQL database")
	}
}

func queueTest(t *testing.T) (context.Context, Worker) {
	t.Helper()
	requireQueueIntegration(t)
	t.Setenv("HGC_NS", "queue-"+rand.Text())
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	w := queueWorker(t, ctx)
	t.Cleanup(w.Store.Close)
	return ctx, w
}

func seedQueue(t *testing.T, ctx context.Context, s *Store, tenant string) domain.Input {
	t.Helper()
	in := domain.Input{Tenant: tenant, ID: "same-id", Title: "initial"}
	l, created, err := s.Create(ctx, in, false, false)
	if err != nil || !created {
		t.Fatalf("create %s: created=%v err=%v", tenant, created, err)
	}
	in.Version = l.Version
	return in
}

func runQueuePair(f func(int)) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() { <-start; f(i) })
	}
	close(start)
	wg.Wait()
}

func TestQueueConcurrentClaimsAndOrdering(t *testing.T) {
	ctx, w := queueTest(t)
	a := seedQueue(t, ctx, w.Store, "a")
	a.Title = "changed"
	if _, err := w.Store.Change(ctx, "update", a, nil); err != nil {
		t.Fatal(err)
	}
	seedQueue(t, ctx, w.Store, "b")

	// Insertion order is a1, a2, b1. Both heads may be in flight, but not a2.
	other := queueWorker(t, ctx)
	defer other.Store.Close()
	workers := [2]Worker{w, other}
	var events [2]Event
	var errs [2]error
	runQueuePair(func(i int) {
		events[i], errs[i] = workers[i].claim(ctx)
	})
	heads := make(map[string]Event)
	for i, e := range events {
		if errs[i] != nil || e.ID != a.ID || e.Version != 1 || e.Operation != "create" || e.Attempts != 1 {
			t.Fatalf("worker %d: event=%+v err=%v", i, e, errs[i])
		}
		heads[e.Tenant] = e
	}
	if heads["a"].Seq == 0 || heads["b"].Seq == 0 || heads["a"].Seq == heads["b"].Seq {
		t.Fatalf("expected distinct heads: %+v", events)
	}
	for _, tenant := range []string{"b", "a"} {
		if e, err := w.claim(ctx); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("unexpected claim before acknowledging %s: %+v err=%v", tenant, e, err)
		}
		e := heads[tenant]
		if err := w.Sink.Deliver(ctx, e); err != nil {
			t.Fatal(err)
		}
		if err := w.ack(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	e, err := other.claim(ctx)
	if err != nil || e.Tenant != "a" || e.ID != a.ID || e.Version != 2 || e.Operation != "update" || e.Attempts != 1 {
		t.Fatalf("expected a2: %+v err=%v", e, err)
	}
}

// Use the server's clock for the expiry boundary, even if the client clock differs.
func waitQueueExpiry(t *testing.T, ctx context.Context, s *Store, seq int64) {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var expired bool
		err := s.DB.QueryRowContext(ctx, "SELECT until_at<=NOW(6) FROM hgc_events WHERE ns=? AND seq=?", s.NS, seq).Scan(&expired)
		if err != nil {
			t.Fatal(err)
		}
		if expired {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-tick.C:
		}
	}
}

func checkQueueEvent(t *testing.T, ctx context.Context, s *Store, seq int64, attempts int, done bool, deliveries int) {
	t.Helper()
	var count, sent int
	var finished, released bool
	err := s.DB.QueryRowContext(ctx, `SELECT attempts,done,until_at IS NULL,
		(SELECT COUNT(*) FROM hgc_delivery d WHERE d.ns=e.ns AND d.seq=e.seq AND d.operation=e.operation)
		FROM hgc_events e WHERE e.ns=? AND e.seq=?`, s.NS, seq).Scan(&count, &finished, &released, &sent)
	if err != nil {
		t.Fatal(err)
	}
	if count != attempts || finished != done || released != done || sent != deliveries {
		t.Fatalf("seq=%d attempts=%d done=%v released=%v deliveries=%d, want %d/%v/%v/%d",
			seq, count, finished, released, sent, attempts, done, done, deliveries)
	}
}

func TestQueueCrashRecovery(t *testing.T) {
	requireQueueIntegration(t)
	for _, phase := range []string{"after_claim", "after_delivery"} {
		t.Run(phase, func(t *testing.T) {
			ctx, w := queueTest(t)
			seedQueue(t, ctx, w.Store, "a")
			var old Event
			sent := 0
			func() {
				first := queueWorker(t, ctx)
				defer first.Store.Close() // Drop the first worker's pool without acknowledging.
				first.Lease = 150 * time.Millisecond
				var err error
				old, err = first.claim(ctx)
				if err != nil || old.Attempts != 1 {
					t.Fatalf("initial claim: %+v err=%v", old, err)
				}
				if phase == "after_delivery" {
					if err := first.Sink.Deliver(ctx, old); err != nil {
						t.Fatal(err)
					}
					sent++
				}
			}()
			checkQueueEvent(t, ctx, w.Store, old.Seq, 1, false, sent)
			waitQueueExpiry(t, ctx, w.Store, old.Seq)
			rejectOld := func() {
				t.Helper()
				if err := w.ack(ctx, old); err == nil || err.Error() != "stale lease" {
					t.Fatalf("expired attempt should be rejected, got %v", err)
				}
			}
			rejectOld()
			next, err := w.claim(ctx)
			if err != nil || next.Seq != old.Seq || next.Attempts != 2 {
				t.Fatalf("reclaim: %+v err=%v", next, err)
			}
			rejectOld()
			if err := w.Sink.Deliver(ctx, next); err != nil {
				t.Fatal(err)
			}
			if err := w.ack(ctx, next); err != nil {
				t.Fatal(err)
			}
			checkQueueEvent(t, ctx, w.Store, old.Seq, 2, true, 1)
			if ok, err := w.Once(ctx); err != nil || ok {
				t.Fatalf("expected drained queue: ok=%v err=%v", ok, err)
			}
		})
	}
}

type failingQueueSink struct {
	event Event
	err   error
}

func (s *failingQueueSink) Deliver(_ context.Context, e Event) error {
	s.event = e
	return s.err
}

func TestQueueSinkRetry(t *testing.T) {
	ctx, w := queueTest(t)
	seedQueue(t, ctx, w.Store, "a")
	sink := &failingQueueSink{err: errors.New("sink offline")}
	broken := Worker{Store: w.Store, Sink: sink, Lease: 150 * time.Millisecond}
	if ok, err := broken.Once(ctx); ok || !errors.Is(err, sink.err) {
		t.Fatalf("expected failed delivery: ok=%v err=%v", ok, err)
	}
	seq := sink.event.Seq
	checkQueueEvent(t, ctx, w.Store, seq, 1, false, 0)
	waitQueueExpiry(t, ctx, w.Store, seq)
	if ok, err := w.Once(ctx); err != nil || !ok {
		t.Fatalf("retry: ok=%v err=%v", ok, err)
	}
	checkQueueEvent(t, ctx, w.Store, seq, 2, true, 1)
}

func TestQueueCanceledContext(t *testing.T) {
	ctx, w := queueTest(t)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	in := domain.Input{Tenant: "a", ID: "ignored", Title: "canceled"}
	if _, created, err := w.Store.Create(canceled, in, false, false); created || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled create: created=%v err=%v", created, err)
	}
	if _, err := w.Store.read(ctx, w.Store.DB, in.Tenant, in.ID, false); !errors.Is(err, domain.ErrMissing) {
		t.Fatalf("expected missing lead: %v", err)
	}
	if e, err := w.claim(ctx); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("canceled create queued an event: %+v err=%v", e, err)
	}
	seedQueue(t, ctx, w.Store, "a")
	if ok, err := w.Once(canceled); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled worker: ok=%v err=%v", ok, err)
	}
	e, err := w.claim(ctx)
	if err != nil || e.Attempts != 1 {
		t.Fatalf("expected untouched event: %+v err=%v", e, err)
	}
	checkQueueEvent(t, ctx, w.Store, e.Seq, 1, false, 0)
}

func TestQueueConcurrentChanges(t *testing.T) {
	ctx, w := queueTest(t)
	in := seedQueue(t, ctx, w.Store, "a")
	var errs [2]error
	titles := [2]string{"left", "right"}
	runQueuePair(func(i int) {
		change := in
		change.Title = titles[i]
		_, errs[i] = w.Store.Change(ctx, "update", change, nil)
	})
	winner := 0
	if errs[0] != nil {
		winner = 1
	}
	if errs[winner] != nil || !errors.Is(errs[1-winner], domain.ErrConflict) {
		t.Fatalf("expected one winner and one conflict: %v", errs)
	}
	l, err := w.Store.read(ctx, w.Store.DB, in.Tenant, in.ID, false)
	if err != nil || l.Version != 2 || l.Title != titles[winner] {
		t.Fatalf("committed lead: %+v err=%v", l, err)
	}
	var total, updates int
	err = w.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*),COUNT(CASE WHEN revision=2 AND operation='update' THEN 1 END)
		FROM hgc_events WHERE ns=?`, w.Store.NS).Scan(&total, &updates)
	if err != nil || total != 2 || updates != 1 {
		t.Fatalf("expected one create and one update: total=%d updates=%d err=%v", total, updates, err)
	}
}
