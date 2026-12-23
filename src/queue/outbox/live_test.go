package outbox_test

import (
	"context"
	"database/sql"
	"errors"
	"github.com/huangdijia/hyperf-go/src/data"
	"github.com/huangdijia/hyperf-go/src/queue"
	"github.com/huangdijia/hyperf-go/src/queue/outbox"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type recorder struct {
	n    atomic.Int32
	last atomic.Pointer[queue.Message]
}

func (p *recorder) Publish(_ context.Context, m queue.Message) error {
	p.last.Store(&m)
	p.n.Add(1)
	return nil
}

func TestOutbox(t *testing.T) {
	if os.Getenv("M4B_LIVE") != "1" {
		t.Skip("new lab only")
	}
	db, closeDB, e := data.Open()
	if e != nil {
		t.Fatal(e)
	}
	defer closeDB()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s := outbox.Store{DB: db}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.ExecContext(ctx, q, args...); check(e) }
	exec(outbox.Schema)
	exec("CREATE TABLE hf_test_effect(id INT PRIMARY KEY,n INT NOT NULL)")
	exec("INSERT INTO hf_test_effect VALUES(1,0)")
	m, e := queue.NewMessage("audit:1", "audit", 1)
	check(e)
	tx, e := db.BeginTx(ctx, nil)
	check(e)
	check(outbox.Enqueue(ctx, tx, m))
	check(tx.Rollback())
	p := new(recorder)
	cfg := outbox.Config{ReceiptWait: time.Hour, Batch: 4, MaxSends: 2}
	relay := func(want int) {
		t.Helper()
		n, e := s.Relay(ctx, p, cfg)
		check(e)
		if n != want {
			t.Fatalf("published %d, want %d", n, want)
		}
	}
	relay(0)
	tx, e = db.BeginTx(ctx, nil)
	check(e)
	check(outbox.EnqueueAfter(ctx, tx, m, time.Hour))
	check(tx.Commit())
	relay(0)
	if !errors.Is(s.DeadLetter(ctx, queue.Failure{Message: m}), outbox.ErrMismatch) {
		t.Fatal("parked before first claim")
	}
	exec("UPDATE hf_jobs SET next_at=NOW(6) WHERE job_id=?", m.ID)
	run := func(f func() error) {
		var wg sync.WaitGroup
		for i := 0; i < 12; i++ {
			wg.Go(func() {
				if e := f(); e != nil {
					t.Error(e)
				}
			})
		}
		wg.Wait()
	}
	run(func() error { _, e := s.Relay(ctx, p, cfg); return e })
	if p.n.Load() != 1 {
		t.Fatal("duplicate claim", p.n.Load())
	}
	// Simulate a lost publication and subsequent absent receipt.
	exec("UPDATE hf_jobs SET next_at=NOW(6) WHERE job_id=?", m.ID)
	relay(1)
	exec("UPDATE hf_jobs SET next_at=NOW(6) WHERE job_id=?", m.ID)
	relay(0)
	check(s.Replay(ctx, m.ID))
	relay(1)
	m = *p.last.Load()
	if m.Generation != 1 {
		t.Fatal("missing generation")
	}
	spoof := m
	spoof.Payload = []byte("2")
	if !errors.Is(s.DeadLetter(ctx, queue.Failure{Message: spoof}), outbox.ErrMismatch) {
		t.Fatal("accepted conflicting payload")
	}
	fail := errors.New("handler failed")
	effect := func(c context.Context, tx *sql.Tx, m queue.Message) error {
		_, err := tx.ExecContext(c, "UPDATE hf_test_effect SET n=n+1 WHERE id=1")
		return err
	}
	var registry queue.Registry
	check(registry.Handle(m.Name, s.Wrap(func(c context.Context, tx *sql.Tx, m queue.Message) error {
		if e := effect(c, tx, m); e != nil {
			return e
		}
		return fail
	})))
	w, e := queue.NewWorker(&registry, queue.Policy{Attempts: 2, DeadLetter: s.DeadLetter})
	check(e)
	check(w.Handle(ctx, m))
	var attempts int
	check(db.QueryRowContext(ctx, "SELECT failed_attempts FROM hf_jobs WHERE job_id=? AND state='dead'", m.ID).Scan(&attempts))
	if attempts != 2 {
		t.Fatal(attempts)
	}
	check(s.Replay(ctx, m.ID))
	check(s.DeadLetter(ctx, queue.Failure{Message: m, Attempts: 2}))
	check(s.Wrap(effect)(ctx, m))
	relay(1)
	m = *p.last.Load()
	if m.Generation != 2 {
		t.Fatal("stale delivery changed replay")
	}
	run(func() error { return s.Wrap(effect)(ctx, m) })
	var n int
	check(db.QueryRowContext(ctx, "SELECT n FROM hf_test_effect").Scan(&n))
	if n != 1 || !errors.Is(s.Replay(ctx, m.ID), outbox.ErrNotReplayable) {
		t.Fatal("not idempotent", n)
	}
	relay(0)
	t.Log("delayed job not sent early; stale deliveries ignored after replay; 12 relay claims -> 1 publish; missing receipt reissued; explicit replay after exhaustion and after dead letter; 12 SQL handlers -> 1 committed effect")
}
