package outbox_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hyperf/hyperf-go/src/data"
	"github.com/hyperf/hyperf-go/src/queue"
	"github.com/hyperf/hyperf-go/src/queue/outbox"
)

func TestInboxInputs(t *testing.T) {
	fn := func(context.Context, *sql.Tx, queue.Message) error { return nil }
	if _, err := (outbox.Store{}).Inbox("billing", fn); err == nil {
		t.Fatal("missing database")
	}
	s := outbox.Store{DB: new(sql.DB)}
	for _, name := range []string{"", " x", "x\ny", "\xff", strings.Repeat("a", 256)} {
		if _, err := s.Inbox(name, fn); err == nil {
			t.Fatal("bad subscriber", name)
		}
	}
	if _, err := s.Inbox("billing", nil); err == nil {
		t.Fatal("missing handler")
	}
	h, err := s.Inbox("billing", fn)
	if err != nil {
		t.Fatal(err)
	}
	if err := h(t.Context(), queue.Message{}); !errors.Is(err, queue.ErrInvalid) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := h(ctx, queue.Message{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestLiveInboxCommit(t *testing.T) {
	if os.Getenv("M29_LIVE") != "1" {
		t.Skip("requires isolated MySQL")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	db, closeDB, err := data.Open()
	check(err)
	defer closeDB()
	id := rand.Text()
	table := "test_inbox_" + id
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, query, args...)
		check(err)
	}
	exec(outbox.InboxSchema)
	defer exec("DELETE FROM hf_inbox WHERE message_id=?", id)
	exec("CREATE TABLE " + table + " (n INT NOT NULL) ENGINE=InnoDB")
	defer exec("DROP TABLE " + table)
	exec("INSERT INTO " + table + " VALUES (0)")
	store := outbox.Store{DB: db}
	m, err := queue.NewMessage(id, "credit", 75)
	check(err)
	var calls atomic.Int32
	retry := errors.New("rollback")
	fn := func(ctx context.Context, tx *sql.Tx, _ queue.Message) error {
		if _, err := tx.ExecContext(ctx, "UPDATE "+table+" SET n=n+75"); err != nil {
			return err
		}
		if calls.Add(1) == 1 {
			return retry
		}
		return nil
	}
	h, err := store.Inbox("billing", fn)
	check(err)
	verify := func(want int) {
		t.Helper()
		var total, receipts int
		check(db.QueryRowContext(ctx, "SELECT n FROM "+table).Scan(&total))
		check(db.QueryRowContext(ctx, "SELECT COUNT(*) FROM hf_inbox WHERE message_id=?", id).Scan(&receipts))
		if total != want*75 || receipts != want {
			t.Fatal(total, receipts)
		}
	}
	if err := h(ctx, m); !errors.Is(err, retry) {
		t.Fatal(err)
	}
	verify(0)
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if err := h(ctx, m); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	verify(1)
	m.Generation++
	check(h(ctx, m))
	changed, _ := queue.NewMessage(id, "credit", 99)
	if err := h(ctx, changed); !errors.Is(err, outbox.ErrMismatch) {
		t.Fatal("conflicting payload", err)
	}
	changed = m
	changed.Name = "debit"
	if err := h(ctx, changed); !errors.Is(err, outbox.ErrMismatch) {
		t.Fatal("conflicting name", err)
	}
	verify(1)
	other, err := store.Inbox("audit", fn)
	check(err)
	check(other(ctx, m))
	verify(2)
	if calls.Load() != 3 {
		t.Fatal("unexpected handler runs", calls.Load())
	}
	t.Log("rollback=1 concurrent deliveries=32 billing commits=1 audit commits=1")
}
