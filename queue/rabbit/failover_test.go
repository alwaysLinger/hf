package rabbit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/hyperf/hf/interop/orderstore"
	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/queue/outbox"
	amqp "github.com/rabbitmq/amqp091-go"
)

// Run against a disposable three-member quorum queue and a separate MySQL.
// Only the supervising script has the container IDs and controls the outage.
func TestM38QuorumFailover(t *testing.T) {
	election := os.Getenv("M38_RABBIT")
	if election == "" {
		t.Skip("requires .github/checks/messaging/failover-rabbit.sh")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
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
	_, err = db.ExecContext(ctx, outbox.InboxSchema)
	check(err)
	_, err = db.ExecContext(ctx, "CREATE TABLE credits (id VARBINARY(255) PRIMARY KEY, amount INT NOT NULL, writes INT NOT NULL) ENGINE=InnoDB")
	check(err)
	// A repeated business callback would increment both counters, even if
	// a duplicate delivery used the same ID.
	apply, err := (outbox.Store{DB: db}).Inbox("billing", func(ctx context.Context, tx *sql.Tx, m queue.Message) error {
		amount, err := strconv.Atoi(string(m.Payload))
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO credits VALUES(?,?,1) ON DUPLICATE KEY UPDATE amount=amount+?, writes=writes+1", m.ID, amount, amount)
		return err
	})
	check(err)

	connect := func(port int) *Driver {
		t.Helper()
		url := fmt.Sprintf("amqp://hf38:%s@127.0.0.1:%d/", os.Getenv("M38_RABBIT_PASSWORD"), port)
		d, err := New(Config{URL: url, Queue: "m38"})
		check(err)
		t.Cleanup(func() { _ = d.Close() })
		return d
	}
	old := connect(18561)
	closed := old.conn.NotifyClose(make(chan *amqp.Error, 1))
	amounts := []int{11, 23, 37, 49, 53}
	messages := make([]queue.Message, len(amounts))
	for i, amount := range amounts {
		messages[i], err = queue.NewMessage(fmt.Sprintf("order-%d", i+1), "credit", amount)
		check(err)
		if i < 4 {
			check(old.Publish(ctx, messages[i]))
		}
	}
	deliveries := map[string]int{}
	// The first message is acknowledged. Hold the second handler open
	// until the replacement has committed and acknowledged the remaining IDs.
	var next *Driver
	first, stopFirst := context.WithCancel(ctx)
	defer stopFirst()
	err = old.Consume(first, func(work context.Context, m queue.Message) error {
		if len(deliveries) >= 2 || m.ID != messages[len(deliveries)].ID {
			return fmt.Errorf("unexpected initial ID %s", m.ID)
		}
		deliveries[m.ID]++
		if err := apply(work, m); err != nil {
			return err
		}
		if m.ID == messages[0].ID {
			return nil
		}
		fmt.Println("M38-stop-rabbit=r1")
		select {
		case <-closed:
		case <-ctx.Done():
			return ctx.Err()
		}
		// Wait for the supervisor to observe a new quorum leader. Neither
		// the old TCP disconnect nor a successful dial proves that election.
		for {
			if _, err := os.Stat(election); err == nil {
				break
			} else if !os.IsNotExist(err) {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
		next = connect(18562)
		check(next.Publish(ctx, messages[4]))
		run, stop := context.WithCancel(ctx)
		defer stop()
		seen := map[string]bool{}
		err := next.Consume(run, func(work context.Context, redelivery queue.Message) error {
			id := redelivery.ID
			if seen[id] || id == messages[0].ID {
				return fmt.Errorf("unexpected repeat %s", id)
			}
			seen[id] = true
			deliveries[id]++
			if err := apply(work, redelivery); err != nil {
				return err
			}
			if len(seen) == 4 {
				stop()
			}
			return nil
		})
		if !errors.Is(err, context.Canceled) || len(seen) != 4 {
			t.Fatalf("takeover: %v IDs=%v", err, seen)
		}
		// If ACK were skipped or succeeded, the next iteration would
		// return context.Canceled even if the deliveries channel is closed.
		stopFirst()
		return nil // late ACK on the old channel
	})
	if !errors.Is(err, amqp.ErrClosed) || next == nil || !old.conn.IsClosed() {
		t.Fatalf("expected late ACK on closed channel, got %v", err)
	}
	for i, m := range messages {
		want := 1
		if i == 1 {
			want = 2
		}
		var amount, writes, complete int
		check(db.QueryRowContext(ctx, `SELECT amount,writes,completed FROM credits JOIN hf_inbox ON id=message_id
            WHERE subscriber='billing' AND id=?`, m.ID).Scan(&amount, &writes, &complete))
		if deliveries[m.ID] != want || amount != amounts[i] || writes != 1 || complete != 1 {
			t.Fatalf("ID=%s deliveries=%d amount=%d writes=%d completed=%d", m.ID, deliveries[m.ID], amount, writes, complete)
		}
		t.Logf("ID=%s deliveries=%d amount=%d writes=%d completed=%d", m.ID, deliveries[m.ID], amount, writes, complete)
	}
	ch, err := next.conn.Channel()
	check(err)
	defer ch.Close()
	// QueueInspect may include the dead node's inactive consumer until
	// rejoin. The supervisor also checks active consumers and unacked messages.
	q, err := ch.QueueInspect("m38")
	check(err)
	if q.Messages != 0 || len(deliveries) != len(messages) {
		t.Fatal(q, deliveries)
	}
	t.Log("quorum: 5 IDs, 6 deliveries, 5 SQL effects, late ACK refused")
}
