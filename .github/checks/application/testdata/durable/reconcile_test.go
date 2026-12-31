package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"example.org/shop/modules/app"
	"github.com/go-sql-driver/mysql"
	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/hftest/factory"
	"github.com/hyperf/hf/orm"
)

func seedOrders(t *testing.T, db *sql.DB) {
	t.Helper()
	fixtureTable(t, db, "app_orders", `CREATE TABLE app_orders (
		id BIGINT PRIMARY KEY, tenant BIGINT NOT NULL, balance BIGINT NOT NULL,
		version BIGINT NOT NULL, enabled BOOLEAN NOT NULL, deleted_at BIGINT NULL
	) ENGINE=InnoDB`)
	fixtureTable(t, db, "app_refunds", `CREATE TABLE app_refunds (
		id VARBINARY(100) PRIMARY KEY, order_id BIGINT NOT NULL, tenant BIGINT NOT NULL,
		amount BIGINT NOT NULL, deleted_at BIGINT NULL
	) ENGINE=InnoDB`)
	ctx := t.Context()
	orders := factory.New(func(id uint64) app.Order {
		return app.Order{ID: int64(id), Tenant: 7, Balance: 100, Version: 1, Enabled: true}
	})
	rows, err := orders.MakeMany(1, 52)
	requireOK(t, err)
	rows[50].Tenant = 8
	rows[51].DeletedAt = sql.NullInt64{Int64: 123, Valid: true}
	repo := app.OrderRepo()
	insert := func(ctx context.Context, tx *transaction.Scope, order app.Order) error {
		return repo.Insert(ctx, tx, order.ID, order)
	}
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		// Reuse the same outer transaction to expose a missing savepoint rollback.
		bad := []app.Order{rows[0], rows[1], rows[0]}
		err := factory.CreateMany(ctx, tx.Nested, bad, insert)
		var row *factory.RowError
		var duplicate *mysql.MySQLError
		if !errors.As(err, &row) || row.Row != 3 || !errors.As(err, &duplicate) || duplicate.Number != 1062 {
			return fmt.Errorf("expected duplicate at row 3, got %v", err)
		}
		if err := factory.CreateMany(ctx, tx.Nested, rows, insert); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO app_refunds VALUES
			('prior-a',2,7,8,NULL), ('prior-b',2,7,3,NULL), ('prior-c',50,7,5,NULL),
			('foreign',3,8,9,NULL), ('deleted',4,7,6,123)`)
		return err
	})
	if out.State != transaction.Committed || out.Err != nil {
		t.Fatal("order fixtures", out)
	}
}

type measuredReads struct {
	*sql.DB
	calls int
}

func (db *measuredReads) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	db.calls++
	return db.DB.QueryContext(ctx, query, args...)
}

func (db *measuredReads) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	db.calls++
	return db.DB.QueryRowContext(ctx, query, args...)
}

func reconcileOrders(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := t.Context()
	tenant := database.Query{}.Where("tenant", "=", 7)
	chunkSQL := &measuredReads{DB: db}
	var ids []int64
	var balance int64
	err := app.OrderRepo().ChunkByID(ctx, chunkSQL, tenant.Where("deleted_at", "=", nil), 17, func(batch []app.Order) (bool, error) {
		for _, order := range batch {
			id := int64(len(ids) + 1)
			want := app.Order{ID: id, Tenant: 7, Balance: 100, Version: 1, Enabled: true}
			if id == 1 {
				want.Balance, want.Version, want.Enabled = 75, 2, false
			}
			if order != want {
				return false, fmt.Errorf("order %d: got %+v, want %+v", id, order, want)
			}
			ids = append(ids, order.ID)
			balance += order.Balance
		}
		return true, nil
	})
	requireOK(t, err)
	if len(ids) != 50 || balance != 4975 || chunkSQL.calls != 3 {
		t.Fatalf("orders %d, balance %d, chunk queries %d", len(ids), balance, chunkSQL.calls)
	}

	type refund struct {
		ID                      string
		OrderID, Tenant, Amount int64
		DeletedAt               sql.NullInt64
	}
	repo, err := database.NewRepository(database.Model[refund]{
		Table: "app_refunds", Key: "id", Columns: []string{"order_id", "tenant", "amount", "deleted_at"},
		Values: func(r refund) []any { return []any{r.OrderID, r.Tenant, r.Amount, r.DeletedAt} },
		Dest:   func(r *refund) []any { return []any{&r.ID, &r.OrderID, &r.Tenant, &r.Amount, &r.DeletedAt} },
	})
	requireOK(t, err)
	model, err := orm.New(repo, orm.Options[refund, string]{
		Key: func(r refund) string { return r.ID }, DeletedAt: "deleted_at",
		Deleted: func(r refund) bool { return r.DeletedAt.Valid },
		Mark: func(r *refund, at *time.Time) {
			r.DeletedAt = sql.NullInt64{}
			if at != nil {
				r.DeletedAt = sql.NullInt64{Int64: at.Unix(), Valid: true}
			}
		},
	})
	requireOK(t, err)
	// Read all ledger rows independently, without ORM visibility or grouping.
	details, err := repo.List(ctx, db, database.Query{})
	requireOK(t, err)
	want := make(map[int64]int64)
	var amount int64
	for _, r := range details {
		if r.Tenant == 7 && !r.DeletedAt.Valid {
			want[r.OrderID]++
			amount += r.Amount
		}
	}
	if len(details) != 6 || want[1] != 1 || want[2] != 2 || want[50] != 1 || len(want) != 3 || amount != 41 {
		t.Fatalf("unexpected ledger %v", details)
	}
	countSQL, existsSQL := &measuredReads{DB: db}, &measuredReads{DB: db}
	counts, err := orm.WithCount(ctx, countSQL, model, tenant, "order_id", ids)
	requireOK(t, err)
	exists, err := orm.WithExists(ctx, existsSQL, model, tenant, "order_id", ids)
	requireOK(t, err)
	if countSQL.calls != 1 || existsSQL.calls != 1 || len(counts) != len(ids) || len(exists) != len(ids) {
		t.Fatalf("queries %d/%d, map sizes %d/%d", countSQL.calls, existsSQL.calls, len(counts), len(exists))
	}
	for _, id := range ids {
		n, counted := counts[id]
		found, checked := exists[id]
		if !counted || !checked || n != want[id] || found != (want[id] > 0) {
			t.Fatalf("COUNT_MISMATCH: order %d count %d exists %t want %d", id, n, found, want[id])
		}
	}
	t.Logf("orders=%d balance=%d visible refund amount=%d queries chunk/count/exists=%d/%d/%d",
		len(ids), balance, amount, chunkSQL.calls, countSQL.calls, existsSQL.calls)
}
