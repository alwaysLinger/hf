// This module and its test providers are installed only in an isolated application.
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"

	"github.com/go-sql-driver/mysql"
	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/hftest/factory"
	"github.com/hyperf/hf/hftest/fake"
	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/validation"
	"github.com/hyperf/hf/web"
)

var (
	Injected      = errors.New("injected rollback")
	PublishFailed = errors.New("notification unavailable")
)

// Each test builds one application and runs one request at a time.
type Probe struct {
	Allow        bool
	AfterWrite   error
	BeforeCommit func(context.Context) error
	Outcome      transaction.Outcome
	Writes       []string
}

//hyperf:provide
func NewProbe() *Probe {
	return &Probe{Allow: true, Outcome: transaction.Outcome{State: transaction.NotStarted}}
}

//hyperf:provide
func Notifications() *fake.Publisher {
	if os.Getenv("SHOP_NOTIFY_FAIL") == "1" {
		return fake.NewPublisher(PublishFailed)
	}
	return fake.NewPublisher(nil)
}

//hyperf:route POST /refund
func Refund(r *http.Request, db *sql.DB, jobs queue.Publisher, p *Probe) (web.Response, error) {
	type request struct {
		Amount int64 `bind:"json,amount" json:"amount"`
	}
	input, err := web.Bind(r, 1024, validation.FormRequest[request]{
		Authorize: func(context.Context) (bool, error) { return p.Allow, nil },
	})
	if err != nil {
		return web.Response{}, err
	}
	if input.Amount <= 0 {
		return web.Response{}, &web.HTTPError{Status: 422}
	}
	msg, err := queue.NewMessage("refund-1", "refund.notify", input)
	if err != nil {
		return web.Response{}, err
	}
	ctx := r.Context()
	p.Outcome = transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		result, err := tx.ExecContext(ctx, "UPDATE trial_order SET balance=balance-? WHERE id=1 AND balance>=?", input.Amount, input.Amount)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return &web.HTTPError{Status: 409}
		}
		if p.AfterWrite != nil {
			return p.AfterWrite
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO trial_refund(id,amount) VALUES (?,?)", msg.ID, input.Amount); err != nil {
			return err
		}
		notify := func(ctx context.Context) error { return jobs.Publish(ctx, msg) }
		tx.AfterCommit(notify)
		if p.BeforeCommit != nil {
			return p.BeforeCommit(ctx)
		}
		return nil
	})
	if p.Outcome.State != transaction.Committed {
		return web.Response{}, p.Outcome.Err
	}
	// A failed notification cannot undo the debit. Never replay the refund.
	return web.JSON(200, map[string]bool{"refunded": true, "notified": p.Outcome.Err == nil})
}

//hyperf:command refund status
func Status(ctx context.Context, _ []string, db *sql.DB, jobs *fake.Publisher) (string, error) {
	var balance, entries int
	err := db.QueryRowContext(ctx, "SELECT balance,(SELECT COUNT(*) FROM trial_refund) FROM trial_order WHERE id=1").Scan(&balance, &entries)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d %d %d %d", balance, entries, len(jobs.Attempts()), len(jobs.Published())), nil
}

type Order struct {
	ID        uint64
	Balance   int64
	Enabled   bool
	Quota     int64
	Remark    sql.NullString
	Tenant    int
	DeletedAt sql.NullInt64
	Version   int
}

func Orders() (database.Repository[Order], error) {
	return database.NewRepository(database.Model[Order]{
		Table: "trial_order", Key: "id", Columns: []string{"balance", "enabled", "quota", "remark", "tenant", "deleted_at", "version"},
		Values: func(o Order) []any {
			return []any{o.Balance, o.Enabled, o.Quota, o.Remark, o.Tenant, o.DeletedAt, o.Version}
		},
		Dest: func(o *Order) []any {
			return []any{&o.ID, &o.Balance, &o.Enabled, &o.Quota, &o.Remark, &o.Tenant, &o.DeletedAt, &o.Version}
		},
	})
}

func Insert(ctx context.Context, tx *transaction.Scope, o Order) error {
	repo, err := Orders()
	if err != nil {
		return err
	}
	return repo.Insert(ctx, tx, o.ID, o)
}

// Import keeps the caller's transaction usable after a rejected batch.
func Import(ctx context.Context, tx *transaction.Scope, rows []Order, after transaction.Hook) error {
	err := factory.CreateMany(ctx, tx.Nested, rows, func(ctx context.Context, tx *transaction.Scope, row Order) error {
		if err := Insert(ctx, tx, row); err != nil {
			return err
		}
		tx.AfterCommit(after)
		return nil
	})
	if err != nil {
		return fmt.Errorf("import orders: %w", err)
	}
	return nil
}

// DuplicateAt checks both the batch position and the underlying MySQL failure.
func DuplicateAt(err error, position int) bool {
	var row *factory.RowError
	var conflict *mysql.MySQLError
	return errors.As(err, &row) && row.Row == position &&
		errors.As(row, &conflict) && conflict.Number == 1062
}

// Record the SQL actually sent to the disposable MySQL instance.
type writer struct {
	*sql.DB
	probe *Probe
}

func (w writer) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	w.probe.Writes = append(w.probe.Writes, q)
	return w.DB.ExecContext(ctx, q, args...)
}

//hyperf:route PATCH /order
func Edit(r *http.Request, db *sql.DB, p *Probe) (web.Response, error) {
	type patch struct {
		Enabled web.Optional[bool]    `bind:"json,enabled,optional" json:"enabled"`
		Quota   web.Optional[int64]   `bind:"json,quota,optional" json:"quota"`
		Remark  web.Optional[*string] `bind:"json,remark,optional" json:"remark"`
	}
	input, err := web.Bind(r, 1024, validation.FormRequest[patch]{Authorize: func(context.Context) (bool, error) { return p.Allow, nil }})
	if err != nil {
		return web.Response{}, err
	}
	changes := make(map[string]any)
	if v, ok := input.Enabled.Get(); ok {
		changes["enabled"] = v
	}
	if v, ok := input.Quota.Get(); ok {
		changes["quota"] = v
	}
	if v, ok := input.Remark.Get(); ok {
		changes["remark"] = v
	}
	if len(changes) > 0 {
		repo, err := Orders()
		if err != nil {
			return web.Response{}, err
		}
		if _, err := repo.UpdateColumns(r.Context(), writer{db, p}, 1, changes); err != nil {
			return web.Response{}, err
		}
	}
	return web.JSON(200, changes)
}
