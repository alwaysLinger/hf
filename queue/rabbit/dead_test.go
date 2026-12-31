package rabbit

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/di"
	"github.com/hyperf/hf/interop/orderstore"
	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/queue/outbox"
	amqp "github.com/rabbitmq/amqp091-go"
)

func TestDeadQueueInputs(t *testing.T) {
	cfg := Config{URL: "amqp://localhost", Queue: "orders"}
	for _, dead := range []string{"", " ", cfg.Queue, strings.Repeat("a", 256)} {
		if _, err := NewWithDeadLetter(cfg, dead); err == nil || !strings.Contains(err.Error(), "distinct") {
			t.Fatal("invalid dead queue", err)
		}
	}
}

func brokerConfig(t *testing.T) Config {
	t.Helper()
	pw := os.Getenv("M4_RABBIT_PASSWORD")
	if os.Getenv("M29_LIVE") != "1" || len(pw) != 36 {
		t.Skip("requires disposable RabbitMQ")
	}
	return Config{URL: "amqp://hf4:" + pw + "@127.0.0.1:15672/", Queue: "orders." + rand.Text()}
}

func TestLiveNativeDeadLetter(t *testing.T) {
	cfg := brokerConfig(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dead := cfg.Queue + ".dead"
	d, err := NewWithDeadLetter(cfg, dead)
	check(err)
	defer d.Close()
	ch, err := d.conn.Channel()
	check(err)
	defer ch.Close()
	defer ch.QueueDelete(dead, false, false, false)
	defer ch.QueueDelete(cfg.Queue, false, false, false)
	retry, _ := queue.NewMessage("retry", "charge", 1)
	check(d.Publish(ctx, retry))
	temporary := errors.New("unavailable")
	if err := d.Consume(ctx, func(context.Context, queue.Message) error { return temporary }); !errors.Is(err, temporary) {
		t.Fatal(err)
	}
	// The broker must requeue a temporary business error even when the
	// worker's scope also reports a permanent cleanup error.
	closed := 0
	service := di.NewScoped(func(context.Context) (int, func() error, error) {
		return 0, func() error { closed++; return queue.ErrPermanent }, nil
	})
	var registry queue.Registry
	check(registry.Handle("charge", func(ctx context.Context, _ queue.Message) error {
		if _, err := service.Get(ctx); err != nil {
			return err
		}
		return temporary
	}))
	worker, err := queue.NewWorker(&registry, queue.Policy{})
	check(err)
	attempt, stopAttempt := context.WithTimeout(ctx, 3*time.Second)
	err = d.Consume(attempt, worker.Handle)
	stopAttempt()
	if !errors.Is(err, temporary) || !errors.Is(err, queue.ErrPermanent) || closed != 1 {
		state, inspectErr := ch.QueueInspect(dead)
		check(inspectErr)
		t.Fatalf("expected requeue: returned %v, released %d, dead %d", err, closed, state.Messages)
	}

	once := func(id string) {
		t.Helper()
		run, stop := context.WithCancel(ctx)
		defer stop()
		err := d.Consume(run, func(_ context.Context, m queue.Message) error {
			if m.ID == "bad" {
				return queue.Permanent(errors.New("invalid order"))
			}
			if m.ID != id {
				return errors.New("unexpected message")
			}
			stop()
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatal(id, err)
		}
	}
	once("retry")
	malformed := []byte("not-json")
	check(ch.PublishWithContext(ctx, "", cfg.Queue, false, false, amqp.Publishing{Body: malformed}))
	// A synchronous method on this channel orders the malformed publication
	// before publishing the next two messages on their dedicated channels.
	_, err = ch.QueueInspect(cfg.Queue)
	check(err)
	bad, _ := queue.NewMessage("bad", "charge", 2)
	body, _ := queue.Encode(bad)
	good, _ := queue.NewMessage("ok", "charge", 3)
	check(d.Publish(ctx, bad))
	check(d.Publish(ctx, good))
	once("ok")
	for _, want := range [][]byte{malformed, body} {
		for {
			row, ok, err := ch.Get(dead, false)
			check(err)
			if !ok {
				check(ctx.Err())
				time.Sleep(20 * time.Millisecond)
				continue
			}
			if !bytes.Equal(row.Body, want) || row.Headers["x-first-death-reason"] != "rejected" || row.Headers["x-first-death-queue"] != cfg.Queue {
				t.Fatal("missing original body or broker death headers", row.Headers)
			}
			check(row.Ack(false))
			break
		}
	}
	for _, name := range []string{cfg.Queue, dead} {
		state, err := ch.QueueInspect(name)
		check(err)
		if state.Messages != 0 || state.Consumers != 0 {
			t.Fatal(state)
		}
	}
	t.Log("transient requeued, malformed and permanent rejected to DLQ, next valid message acknowledged")
}

func TestLiveDisconnectAfterCommit(t *testing.T) {
	cfg := brokerConfig(t)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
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
	id := rand.Text()
	table := "test_ack_" + id
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, query, args...)
		check(err)
	}
	exec(outbox.InboxSchema)
	defer exec("DELETE FROM hf_inbox WHERE message_id=?", id)
	exec("CREATE TABLE " + table + " (amount INT NOT NULL) ENGINE=InnoDB")
	defer exec("DROP TABLE " + table)
	exec("INSERT INTO " + table + " VALUES (0)")
	commits := 0
	h, err := (outbox.Store{DB: db}).Inbox("billing", func(ctx context.Context, tx *sql.Tx, m queue.Message) error {
		commits++
		_, err := tx.ExecContext(ctx, "UPDATE "+table+" SET amount=amount+75")
		return err
	})
	check(err)
	first, err := New(cfg)
	check(err)
	defer first.Close()
	m, _ := queue.NewMessage(id, "credit", 75)
	check(first.Publish(ctx, m))
	disconnected := false
	err = first.Consume(ctx, func(ctx context.Context, m queue.Message) error {
		if err := h(ctx, m); err != nil {
			return err
		}
		// Tear down the real AMQP connection before Consume can ACK.
		disconnected = true
		_ = first.conn.CloseDeadline(time.Now())
		return nil
	})
	if err == nil || !disconnected || !first.conn.IsClosed() {
		t.Fatal("expected failed ACK", err)
	}
	second, err := New(cfg)
	check(err)
	defer second.Close()
	ch, err := second.conn.Channel()
	check(err)
	defer ch.Close()
	defer ch.QueueDelete(cfg.Queue, false, false, false)
	run, stop := context.WithCancel(ctx)
	defer stop()
	redelivered := false
	err = second.Consume(run, func(ctx context.Context, m queue.Message) error {
		if m.ID != id {
			return errors.New("unexpected message")
		}
		if err := h(ctx, m); err != nil {
			return err
		}
		redelivered = true
		stop()
		return nil
	})
	if !errors.Is(err, context.Canceled) || !redelivered {
		t.Fatal("missing redelivery", err)
	}
	state, err := ch.QueueInspect(cfg.Queue)
	check(err)
	var total int
	check(db.QueryRowContext(ctx, "SELECT amount FROM "+table).Scan(&total))
	if commits != 1 || total != 75 || state.Messages != 0 || state.Consumers != 0 {
		t.Fatal(commits, total, state)
	}
	t.Log("AMQP disconnected before ACK, fresh consumer redelivered, SQL writes=1 amount=75 ready=0")
}
