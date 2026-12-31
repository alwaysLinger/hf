// Copied into a generated application. Only run on empty, disposable services.
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/queue/outbox"
	"github.com/hyperf/hf/queue/redisstream"
	"github.com/redis/go-redis/v9"
)

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

const fixtureDSN = "m3:m3test@tcp(127.0.0.1:13306)/m3test?timeout=3s&readTimeout=5s&writeTimeout=5s"

func connect(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("mysql", fixtureDSN)
	requireOK(t, err)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func fixtureTable(t *testing.T, db *sql.DB, table, ddl string) {
	t.Helper()
	// Do not adopt or remove an existing table, even if another runner races us.
	_, err := db.ExecContext(t.Context(), strings.Replace(ddl, "CREATE TABLE IF NOT EXISTS", "CREATE TABLE", 1))
	requireOK(t, err)
	t.Cleanup(func() {
		if _, err := db.Exec("DROP TABLE " + table); err != nil {
			t.Error(err)
		}
	})
}

func checkNumber(t *testing.T, db *sql.DB, query string, want int, args ...any) {
	t.Helper()
	var got int
	requireOK(t, db.QueryRowContext(t.Context(), query, args...).Scan(&got))
	if got != want {
		t.Fatalf("%s = %d, want %d", query, got, want)
	}
}

func fixtureDB(t *testing.T) *sql.DB {
	t.Helper()
	db := connect(t)
	checkNumber(t, db, "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()", 0)
	fixtureTable(t, db, "hf_jobs", outbox.Schema)
	fixtureTable(t, db, "hf_inbox", outbox.InboxSchema)
	// A repeated migration on this fresh schema must be harmless.
	for _, ddl := range []string{outbox.Schema, outbox.InboxSchema} {
		_, err := db.ExecContext(t.Context(), ddl)
		requireOK(t, err)
	}
	// No unique index here. Every accidental second execution is observable.
	fixtureTable(t, db, "refund_effects", "CREATE TABLE refund_effects(job_id VARBINARY(255) NOT NULL) ENGINE=InnoDB")
	return db
}

var abortRefund = errors.New("abort refund")

func postRefund(ctx context.Context, db *sql.DB, abort bool) transaction.Outcome {
	return transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO refunds VALUES ('refund-1',25)"); err != nil {
			return err
		}
		msg, err := queue.NewMessage("refund-1", "refund.notify", map[string]int{"amount": 25})
		if err != nil {
			return err
		}
		if err := outbox.Enqueue(ctx, tx, msg); err != nil {
			return err
		}
		if abort {
			return abortRefund
		}
		return nil
	})
}

// Start a fresh copy of this generated application's test binary. The two
// intentional crash exits bypass deferred cleanup and all subsequent steps.
func runWorker(t *testing.T, test, phase, stream string, code int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	exe, err := os.Executable()
	requireOK(t, err)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^"+test+"$", "-test.v")
	cmd.Env = append(os.Environ(), "DURABLE_PHASE="+phase, "DURABLE_STREAM="+stream)
	log, err := cmd.CombinedOutput()
	if ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || strings.Contains(string(log), "DATA RACE") || !strings.Contains(string(log), "worker "+phase) {
		t.Fatalf("worker %s: %v, expected exit %d\n%s", phase, err, code, log)
	}
}

func redisClient(t *testing.T) *redis.Client {
	t.Helper()
	r := redis.NewClient(&redis.Options{Addr: "127.0.0.1:16379"})
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r
}

func deliveryWorker(t *testing.T, phase string) {
	t.Log("worker " + phase)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	db := connect(t)
	if phase == "commit" {
		if out := postRefund(ctx, db, false); out.State != transaction.Committed || out.Err != nil {
			t.Fatal(out)
		}
		os.Exit(73)
	}
	r := redisClient(t)
	stream := os.Getenv("DURABLE_STREAM")
	driver, err := redisstream.NewExclusive(redisstream.Config{Client: r, Stream: stream, Group: "refunds", Idle: 500 * time.Millisecond})
	requireOK(t, err)
	defer driver.Close()
	store := outbox.Store{DB: db}
	if phase == "relay" {
		n, err := store.Relay(ctx, driver, outbox.Config{Batch: 5, MaxSends: 3, ReceiptWait: 30 * time.Second})
		requireOK(t, err)
		if n != 1 {
			t.Fatal("expected one publication", n)
		}
		return
	}
	handle := store.Wrap(func(ctx context.Context, tx *sql.Tx, m queue.Message) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO refund_effects VALUES (?)", m.ID)
		return err
	})
	done := make(chan error, 1)
	go func() {
		done <- driver.Consume(ctx, func(ctx context.Context, m queue.Message) error {
			if err := handle(ctx, m); err != nil {
				return err
			}
			if phase == "before-ack" {
				os.Exit(74)
			}
			return nil
		})
	}()
	// Exclusive consumption removes the entry only after a successful XACK.
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			t.Fatal("consumer stopped early", err)
		case <-tick.C:
			n, err := r.XLen(ctx, stream).Result()
			requireOK(t, err)
			if n == 0 {
				cancel()
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatal("consumer shutdown", err)
				}
				return
			}
		}
	}
}

func recoverNotification(t *testing.T, db *sql.DB, jobID string) {
	t.Helper()
	ctx := t.Context()
	r := redisClient(t)
	stream := "hf:refund:" + rand.Text()
	t.Cleanup(func() {
		if err := r.Del(context.Background(), stream).Err(); err != nil {
			t.Error(err)
		}
	})
	checkNumber(t, db, "SELECT COUNT(*) FROM hf_jobs WHERE job_id=? AND state='pending' AND sends=0", 1, jobID)
	runWorker(t, "TestOutboxRestart", "relay", stream, 0)
	if n, err := r.XLen(ctx, stream).Result(); err != nil || n != 1 {
		t.Fatal("missing publication", n, err)
	}
	runWorker(t, "TestOutboxRestart", "before-ack", stream, 74)
	for _, pending := range []int64{1, 0} {
		if pending == 0 {
			runWorker(t, "TestOutboxRestart", "resume", stream, 0)
		}
		state, err := r.XPending(ctx, stream, "refunds").Result()
		requireOK(t, err)
		if state.Count != pending {
			t.Fatalf("pending %d, want %d", state.Count, pending)
		}
		checkNumber(t, db, "SELECT COUNT(*) FROM hf_jobs WHERE job_id=? AND state='done' AND sends=1", 1, jobID)
		checkNumber(t, db, "SELECT COUNT(*) FROM refund_effects WHERE job_id=?", 1, jobID)
	}
}

func TestOutboxRestart(t *testing.T) {
	if phase := os.Getenv("DURABLE_PHASE"); phase != "" {
		deliveryWorker(t, phase)
		return
	}
	db := fixtureDB(t)
	fixtureTable(t, db, "refunds", "CREATE TABLE refunds(id VARBINARY(255) PRIMARY KEY, amount BIGINT NOT NULL) ENGINE=InnoDB")
	if out := postRefund(t.Context(), db, true); out.State != transaction.RolledBack || !errors.Is(out.Err, abortRefund) {
		t.Fatal(out)
	}
	checkNumber(t, db, "SELECT COUNT(*) FROM refunds", 0)
	checkNumber(t, db, "SELECT COUNT(*) FROM hf_jobs", 0)
	runWorker(t, "TestOutboxRestart", "commit", "", 73)
	checkNumber(t, db, "SELECT amount FROM refunds WHERE id='refund-1'", 25)
	recoverNotification(t, db, "refund-1")
}
