package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/queue/outbox"
	"github.com/hyperf/hf/queue/redisstream"
	"github.com/redis/go-redis/v9"
)

// Simulate losing the publisher's reply only after Redis accepted the entry.
type losePublishReply struct{ queue.Publisher }

func (p losePublishReply) Publish(ctx context.Context, m queue.Message) error {
	if err := p.Publisher.Publish(ctx, m); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

func TestOutboxRecovery(t *testing.T) {
	db := fixtureDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	client := redisClient(t)
	stream := "refund:" + rand.Text()
	const group = "refunds"
	driver, err := redisstream.New(redisstream.Config{Client: client, Stream: stream, Group: group})
	requireOK(t, err)
	defer driver.Close()
	store := outbox.Store{DB: db}
	cfg := outbox.Config{Batch: 1, MaxSends: 2, ReceiptWait: 150 * time.Millisecond}
	msg, err := queue.NewMessage(stream, "refund", 42)
	requireOK(t, err)
	tx, err := db.BeginTx(ctx, nil)
	requireOK(t, err)
	defer tx.Rollback()
	requireOK(t, outbox.Enqueue(ctx, tx, msg))
	requireOK(t, tx.Commit())

	assertJob := func(state string, generation, sends, effects int) {
		t.Helper()
		var got string
		var g, n, count int
		requireOK(t, db.QueryRowContext(ctx, `SELECT state, generation, sends,
			(SELECT COUNT(*) FROM refund_effects WHERE job_id=?) FROM hf_jobs WHERE job_id=?`,
			msg.ID, msg.ID).Scan(&got, &g, &n, &count))
		if got != state || g != generation || n != sends || count != effects {
			t.Fatalf("unexpected state=%s generation=%d sends=%d effects=%d", got, g, n, count)
		}
	}
	// Wait for the database clock, without rewriting the journal's deadlines.
	retry := func(want int) {
		t.Helper()
		for {
			var due bool
			requireOK(t, db.QueryRowContext(ctx, "SELECT next_at<=NOW(6) FROM hf_jobs WHERE job_id=?", msg.ID).Scan(&due))
			if due {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		sent, err := store.Relay(ctx, driver, cfg)
		requireOK(t, err)
		if sent != want {
			t.Fatalf("published %d, want %d", sent, want)
		}
	}

	// Redis rejects XADD on an existing string. The failed claim still counts.
	created, err := client.SetNX(ctx, stream, "occupied", time.Minute).Result()
	requireOK(t, err)
	if !created {
		t.Fatal("stream key already in use")
	}
	defer func() { requireOK(t, client.Del(t.Context(), stream).Err()) }()
	if n, err := store.Relay(ctx, driver, cfg); n != 0 || !redis.HasErrorPrefix(err, "WRONGTYPE") {
		t.Fatal("expected Redis type error", n, err)
	}
	assertJob("pending", 0, 1, 0)
	requireOK(t, client.Del(ctx, stream).Err())
	retry(1)
	retry(0)
	assertJob("exhausted", 0, 2, 0)
	requireOK(t, store.Replay(ctx, msg.ID))
	assertJob("pending", 1, 0, 0)

	if n, err := store.Relay(ctx, losePublishReply{driver}, cfg); n != 0 || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("expected lost publication reply", n, err)
	}
	assertJob("pending", 1, 1, 0)
	retry(1)
	assertJob("pending", 1, 2, 0)
	apply := store.Wrap(func(ctx context.Context, tx *sql.Tx, m queue.Message) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO refund_effects(job_id) VALUES (?)", m.ID)
		return err
	})
	conflict := msg
	conflict.Generation, conflict.Payload = 1, []byte("43")
	if err := apply(ctx, conflict); !errors.Is(err, outbox.ErrMismatch) {
		t.Fatal("accepted conflicting payload", err)
	}

	// Drain one stale entry and two copies of the replay. Only generation 1
	// may apply the effect, even though the effects table has no unique key.
	run, stop := context.WithCancel(ctx)
	defer stop()
	generations := []uint64{0, 1, 1}
	deliveries := 0
	err = driver.Consume(run, func(c context.Context, m queue.Message) error {
		if deliveries >= len(generations) || m.ID != msg.ID || m.Generation != generations[deliveries] {
			return fmt.Errorf("unexpected delivery %d, generation %d", deliveries, m.Generation)
		}
		if err := apply(c, m); err != nil {
			return err
		}
		deliveries++
		if deliveries == 1 {
			assertJob("pending", 1, 2, 0)
		}
		if deliveries == len(generations) {
			stop()
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) || deliveries != len(generations) {
		t.Fatal("consume", deliveries, err)
	}
	pending, err := client.XPending(ctx, stream, group).Result()
	requireOK(t, err)
	length, err := client.XLen(ctx, stream).Result()
	requireOK(t, err)
	if length != 3 || pending.Count != 0 {
		t.Fatal("stream entries or pending acknowledgments", length, pending.Count)
	}
	assertJob("done", 1, 2, 1)
	if err := store.Replay(ctx, msg.ID); !errors.Is(err, outbox.ErrNotReplayable) {
		t.Fatal("replayed completed job", err)
	}
	t.Log("Redis rejection, exhaustion, replay and lost reply: 3 deliveries, 1 SQL effect, 0 unacknowledged")
}
