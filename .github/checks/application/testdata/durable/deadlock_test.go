package main

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"example.org/shop/modules/app"
	"github.com/go-sql-driver/mysql"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/orm"
	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/queue/outbox"
)

func TestDeadlockRollback(t *testing.T) {
	db := fixtureDB(t)
	seedOrders(t, db) // Includes a recoverable 1062 using the same outer transaction.
	reader := connect(t)
	repo := app.OrderRepo()
	model, err := orm.New(repo, orm.Options[app.Order, int64]{Key: func(o app.Order) int64 { return o.ID }})
	requireOK(t, err)
	job, err := queue.NewMessage("deadlock", "refund.notify", 1)
	requireOK(t, err)

	for _, path := range []string{"model", "exec", "query", "row"} {
		t.Run(path, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			hooks := 0
			result := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
				tx.AfterCommit(func(context.Context) error { hooks++; return nil })
				_, err := tx.ExecContext(ctx, "UPDATE app_orders SET balance=0 WHERE id=1")
				requireOK(t, err)

				// Hold disjoint locks before attempting either cross-write.
				// InnoDB chooses the lighter transaction as the victim.
				peer, err := db.BeginTx(ctx, nil)
				requireOK(t, err)
				defer peer.Rollback()
				_, err = peer.ExecContext(ctx, "UPDATE app_orders SET version=version+1 WHERE id BETWEEN 2 AND 10")
				requireOK(t, err)
				locked := make(chan error, 1)
				go func() {
					_, err := peer.ExecContext(ctx, "UPDATE app_orders SET version=version+1 WHERE id=1")
					locked <- err
				}()
				const lock = "SELECT balance FROM app_orders WHERE id=2 FOR UPDATE"
				var amount int
				switch path {
				case "model":
					err = model.Update(ctx, tx, app.Order{ID: 2})
				case "exec":
					_, err = tx.ExecContext(ctx, "UPDATE app_orders SET balance=0 WHERE id=2")
				case "query":
					var rows *sql.Rows
					rows, err = tx.QueryContext(ctx, lock)
					if rows != nil {
						rows.Close()
					}
				case "row":
					err = tx.QueryRowContext(ctx, lock).Scan(&amount)
				}
				requireOK(t, <-locked)
				requireOK(t, peer.Commit())
				if !errors.Is(err, &mysql.MySQLError{Number: 1213}) {
					t.Fatalf("expected InnoDB deadlock, got %v", err)
				}

				// Deliberately ignore the original error. Neither the failed
				// transaction nor subsequent calls may leave any durable effects.
				_, write := tx.ExecContext(ctx, "INSERT INTO refund_effects VALUES ('late')")
				rows, query := tx.QueryContext(ctx, "SELECT 1")
				if rows != nil {
					rows.Close()
				}
				scan := tx.QueryRowContext(ctx, "SELECT 1").Scan(&amount)
				insert := repo.Insert(ctx, tx, 99, app.Order{ID: 99})
				enqueue := outbox.Enqueue(ctx, tx, job)
				nested := tx.Nested(ctx, func(*transaction.Scope) error { t.Error("entered another savepoint"); return nil })
				if write == nil || query == nil || scan == nil || insert == nil || enqueue == nil || nested == nil {
					t.Errorf("after deadlock: write=%v query=%v scan=%v insert=%v enqueue=%v nested=%v", write, query, scan, insert, enqueue, nested)
				}
				return abortRefund
			})
			checkNumber(t, reader, "SELECT COUNT(*) FROM refund_effects", 0)
			checkNumber(t, reader, "SELECT COUNT(*) FROM app_orders WHERE id=99 OR balance<>100", 0)
			checkNumber(t, reader, "SELECT COUNT(*) FROM hf_jobs", 0)
			if result.State != transaction.RolledBack || !errors.Is(result.Err, abortRefund) ||
				!errors.Is(result.Err, &mysql.MySQLError{Number: 1213}) || hooks != 0 {
				t.Fatalf("outcome=%+v hooks=%d", result, hooks)
			}
		})
	}
}
