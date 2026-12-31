package database

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/interop/orderstore"
)

// Exercise only the disposable lab. Never retry a transaction whose commit
// could have reached the server. Independent operations can borrow a new session.
func TestLiveConnectionRecovery(t *testing.T) {
	if os.Getenv("M27_LIVE") != "1" {
		t.Skip("requires disposable MySQL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	pool, closeDB, err := orderstore.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	pool.SetMaxOpenConns(1)
	control, closeControl, err := orderstore.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer closeControl()
	table := fmt.Sprintf("disconnect_%d", time.Now().UnixNano())
	if _, err := control.ExecContext(ctx, "CREATE TABLE "+table+" (id INT PRIMARY KEY, label VARCHAR(40)) ENGINE=InnoDB"); err != nil {
		t.Fatal(err)
	}
	defer control.ExecContext(context.Background(), "DROP TABLE "+table)
	r := repo(t, MySQL, table)
	db, err := New(pool)
	if err != nil {
		t.Fatal(err)
	}
	var old, fresh uint64
	calls, hooks := 0, 0
	outcome := db.Within(ctx, func(tx *transaction.Scope) error {
		calls++
		if err := tx.QueryRowContext(ctx, "SELECT CONNECTION_ID()").Scan(&old); err != nil {
			return err
		}
		if err := r.Insert(ctx, tx, 1, item{Label: "pending"}); err != nil {
			return err
		}
		tx.AfterCommit(func(context.Context) error {
			hooks++
			return nil
		})
		_, err := control.ExecContext(ctx, fmt.Sprintf("KILL CONNECTION %d", old))
		return err
	})
	if outcome.State != transaction.Unknown || outcome.Err == nil || calls != 1 || hooks != 0 {
		t.Fatalf("state=%v calls=%d hooks=%d err=%v", outcome.State, calls, hooks, outcome.Err)
	}
	if err := db.QueryRowContext(ctx, "SELECT CONNECTION_ID()").Scan(&fresh); err != nil || fresh == old {
		t.Fatal("session not replaced", old, fresh, err)
	}
	if err := r.Insert(ctx, db, 1, item{Label: "fresh"}); err != nil {
		t.Fatal(err)
	}
	got, err := r.Find(ctx, db, 1)
	if err != nil || got.Label != "fresh" || pool.Stats().InUse != 0 {
		t.Fatal(got, err, pool.Stats())
	}
	t.Log("commit unknown, calls=1 hooks=0, new session usable, in_use=0")
}
