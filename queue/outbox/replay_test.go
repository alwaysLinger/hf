package outbox_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"math"
	"os"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/hyperf/hf/interop/orderstore"
	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/queue/outbox"
)

func TestOutboxReplayAtMissingDB(t *testing.T) {
	if err := (outbox.Store{}).ReplayAt(t.Context(), "job", 0); err == nil || errors.Is(err, outbox.ErrReplayConflict) {
		t.Fatal("missing database", err)
	}
}

func TestOutboxReplayAtClosedDB(t *testing.T) {
	// Close the pool before it opens a network connection.
	db, err := sql.Open("mysql", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	_, want := db.ExecContext(ctx, "SELECT 1")
	err = (outbox.Store{DB: db}).ReplayAt(ctx, "job", 0)
	if want == nil || !errors.Is(err, want) || errors.Is(err, outbox.ErrReplayConflict) || errors.Is(err, outbox.ErrNotReplayable) {
		t.Fatalf("closed database: got %v, want %v", err, want)
	}
}

func TestOutboxReplayAt(t *testing.T) {
	if os.Getenv("M4B_LIVE") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, closeDB, err := orderstore.Open()
	check(err)
	defer closeDB()
	s := outbox.Store{DB: db}
	m, err := queue.NewMessage(rand.Text(), "audit", 1)
	check(err)
	exec := func(q string, args ...any) { t.Helper(); _, err := db.ExecContext(ctx, q, args...); check(err) }
	exec(outbox.Schema)
	if err := s.ReplayAt(ctx, m.ID, 0); !errors.Is(err, outbox.ErrReplayConflict) {
		t.Fatal("missing job", err)
	}
	if err := s.Replay(ctx, m.ID); err != outbox.ErrNotReplayable {
		t.Fatal("legacy conflict", err)
	}
	enqueue := func(msg queue.Message) {
		t.Helper()
		tx, err := db.BeginTx(ctx, nil)
		check(err)
		defer tx.Rollback()
		check(outbox.Enqueue(ctx, tx, msg))
		check(tx.Commit())
	}
	enqueue(m)
	defer exec("DELETE FROM hf_jobs WHERE job_id=?", m.ID)

	type record struct {
		state         string
		generation    uint64
		sends, failed int
	}
	read := func(want record) record {
		t.Helper()
		var got record
		check(db.QueryRowContext(ctx, "SELECT state,generation,sends,failed_attempts FROM hf_jobs WHERE job_id=?", m.ID).Scan(&got.state, &got.generation, &got.sends, &got.failed))
		if got != want {
			t.Fatalf("job=%+v want %+v", got, want)
		}
		return got
	}
	next := func() time.Time {
		t.Helper()
		var at time.Time
		check(db.QueryRowContext(ctx, "SELECT next_at FROM hf_jobs WHERE job_id=?", m.ID).Scan(&at))
		return at
	}
	reject := func(generation uint64, want record) {
		t.Helper()
		before := next()
		err := s.ReplayAt(ctx, m.ID, generation)
		if !errors.Is(err, outbox.ErrReplayConflict) || !errors.Is(err, outbox.ErrNotReplayable) {
			t.Fatalf("replay generation %d: %v", generation, err)
		}
		read(want)
		if !before.Equal(next()) {
			t.Fatal("conflict changed next attempt")
		}
	}
	p := new(recorder)
	relay := func(want int) queue.Message {
		t.Helper()
		n, err := s.Relay(ctx, p, outbox.Config{ReceiptWait: time.Hour, Batch: 1, MaxSends: 1})
		check(err)
		if n != want {
			t.Fatalf("sent %d want %d", n, want)
		}
		return *p.last.Load()
	}

	exhaust := func(generation uint64) record {
		t.Helper()
		exec("UPDATE hf_jobs SET next_at=NOW(6) WHERE job_id=?", m.ID)
		relay(0)
		return read(record{"exhausted", generation, 1, 0})
	}

	first := relay(1)
	check(s.DeadLetter(ctx, queue.Failure{Message: first, Attempts: 3}))
	// Both operators inspect the same parked generation before either acts.
	a := read(record{"dead", 0, 1, 3})
	b := read(a)
	check(s.ReplayAt(ctx, m.ID, a.generation))
	read(record{"pending", 1, 0, 0})
	second := relay(1)
	check(s.DeadLetter(ctx, queue.Failure{Message: second, Attempts: 4}))
	current := record{"dead", 1, 1, 4}
	read(current)
	reject(b.generation, current)
	reject(2, current)
	canceled, stop := context.WithCancel(ctx)
	stop()
	if err := s.ReplayAt(canceled, m.ID, 1); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation", err)
	}

	// Only a fresh approval may reset this budget. Race identical approvals.
	reviewed := read(current)
	start := make(chan struct{})
	results := make(chan error, 12)
	for range cap(results) {
		go func() { <-start; results <- s.ReplayAt(ctx, m.ID, reviewed.generation) }()
	}
	close(start)
	successes := 0
	for range cap(results) {
		if err := <-results; err == nil {
			successes++
		} else if !errors.Is(err, outbox.ErrReplayConflict) {
			t.Error(err)
		}
	}
	if successes != 1 {
		t.Fatal("successful replays", successes)
	}
	reject(2, record{"pending", 2, 0, 0})

	calls := 0
	finish := s.Wrap(func(context.Context, *sql.Tx, queue.Message) error { calls++; return nil })
	for _, late := range []queue.Message{first, second} {
		check(finish(ctx, late))
		check(s.DeadLetter(ctx, queue.Failure{Message: late, Attempts: 5}))
	}
	read(record{"pending", 2, 0, 0})
	third := relay(1)
	exhausted := exhaust(2)
	reject(1, exhausted)
	check(s.ReplayAt(ctx, m.ID, exhausted.generation))
	read(record{"pending", 3, 0, 0})
	last := relay(1)
	check(finish(ctx, third))
	read(record{"pending", 3, 1, 0})
	check(finish(ctx, last))
	check(finish(ctx, last))
	reject(3, record{"done", 3, 1, 0})
	if calls != 1 || !errors.Is(s.Replay(ctx, m.ID), outbox.ErrNotReplayable) {
		t.Fatal("completed job replayed", calls)
	}
	t.Log("dead/0 -> pending/1 -> dead/1, stale approval rejected with 1 send and 4 attempts intact, 12 fresh approvals -> 1 reset, exhausted/2 -> pending/3 -> done/3")

	// On a separate job the late receipt wins before the approved replay.
	m, err = queue.NewMessage(rand.Text(), "audit", 2)
	check(err)
	enqueue(m)
	defer exec("DELETE FROM hf_jobs WHERE job_id=?", m.ID)
	calls = 0
	late := relay(1)
	approved := exhaust(0)
	check(finish(ctx, late))
	done := read(record{"done", 0, 1, 0})
	reject(approved.generation, done)
	check(finish(ctx, late))
	if calls != 1 {
		t.Fatal("late receipt handler calls", calls)
	}
	t.Log("exhausted/0 -> done/0 before replay, approval rejected and duplicate ignored")
}

func TestOutboxReplayAtUnsigned(t *testing.T) {
	if os.Getenv("M4B_LIVE") != "1" {
		t.Skip("requires isolated MySQL")
	}
	db, closeDB, err := orderstore.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	ctx := t.Context()
	s := outbox.Store{DB: db}
	id := rand.Text()
	m, err := queue.NewMessage(id, "audit", 1)
	if err != nil {
		t.Fatal(err)
	}
	body, err := queue.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	const last uint64 = math.MaxUint64
	if _, err := db.ExecContext(ctx, outbox.Schema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO hf_jobs(job_id,envelope,state,generation,sends,failed_attempts) VALUES(?,?,'dead',?,1,2)", id, body, last-1); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.ExecContext(ctx, "DELETE FROM hf_jobs WHERE job_id=?", id); err != nil {
			t.Error(err)
		}
	}()
	if err := s.ReplayAt(ctx, id, last-2); !errors.Is(err, outbox.ErrReplayConflict) {
		t.Fatal("adjacent generation accepted", err)
	}
	if err := s.ReplayAt(ctx, id, last-1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE hf_jobs SET state='exhausted',sends=1 WHERE job_id=?", id); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplayAt(ctx, id, last); !errors.Is(err, outbox.ErrReplayConflict) {
		t.Fatal("overflow", err)
	}
	var generation uint64
	var sends int
	if err := db.QueryRowContext(ctx, "SELECT generation,sends FROM hf_jobs WHERE job_id=? AND state='exhausted'", id).Scan(&generation, &sends); err != nil || generation != last || sends != 1 {
		t.Fatal(generation, sends, err)
	}
	t.Log("unsigned near limit: adjacent approval rejected, MaxUint64-1 -> MaxUint64, overflow rejected")
}
