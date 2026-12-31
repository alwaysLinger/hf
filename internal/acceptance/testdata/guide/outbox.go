package app

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/queue/outbox"
)

func recordRefund(ctx context.Context, db *sql.DB, id string, cents int64) transaction.Outcome {
	return transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		if id == "" || len(id) > 200 || cents <= 0 {
			return errors.New("invalid refund")
		}
		msg, err := queue.NewMessage("refund-"+id, "refund.completed", id)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO refunds(id,cents) VALUES(?,?)", id, cents); err != nil {
			return err
		}
		return outbox.Enqueue(ctx, tx, msg)
	})
}

func relayRefunds(ctx context.Context, db *sql.DB, p queue.Publisher) (int, error) {
	return (outbox.Store{DB: db}).Relay(ctx, p, outbox.Config{
		Batch: 50, MaxSends: 5, ReceiptWait: 30 * time.Second,
	})
}

func refundHandler(db *sql.DB) queue.Handler {
	return (outbox.Store{DB: db}).Wrap(func(ctx context.Context, tx *sql.Tx, m queue.Message) error {
		if m.Name != "refund.completed" {
			return errors.New("unexpected task")
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO notices(job_id) VALUES(?)", m.ID)
		return err
	})
}
