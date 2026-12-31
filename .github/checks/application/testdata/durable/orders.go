// Installed only in a generated acceptance application with a fixed test identity.
package app

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"example.org/shop/modules/request_refund"
	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/queue/outbox"
	"github.com/hyperf/hf/validation"
	"github.com/hyperf/hf/web"
)

type Order struct {
	ID, Tenant, Balance, Version int64
	Enabled                      bool
	DeletedAt                    sql.NullInt64
}

func OrderRepo() database.Repository[Order] {
	repo, err := database.NewRepository(database.Model[Order]{
		Table: "app_orders", Key: "id", Columns: []string{"tenant", "balance", "version", "enabled", "deleted_at"},
		Values: func(o Order) []any { return []any{o.Tenant, o.Balance, o.Version, o.Enabled, o.DeletedAt} },
		Dest:   func(o *Order) []any { return []any{&o.ID, &o.Tenant, &o.Balance, &o.Version, &o.Enabled, &o.DeletedAt} },
	})
	if err != nil {
		panic(err)
	}
	return repo
}

type RefundProbe struct{ Abort, RolledBack bool }

//hyperf:provide
func NewRefundProbe() *RefundProbe { return &RefundProbe{} }

var conflict = errors.New("order conflict")
var afterEnqueue = errors.New("abort after enqueue")

//hyperf:route PATCH /orders/{id}/refund/{amount}
func Refund(r *http.Request, db *sql.DB, probe *RefundProbe) (web.Response, error) {
	ctx := r.Context()
	tenant := int64(7) // Test principal, never taken from the JSON body.
	input, err := request_refund.Bind(r, validation.Allow)
	if err != nil {
		return web.Response{}, err
	}
	enabled, set := input.Enabled.Get()
	_, quota := input.Quota.Get()
	_, remark := input.Remark.Get()
	id, idErr := strconv.ParseInt(r.PathValue("id"), 10, 64)
	amount, amountErr := strconv.ParseInt(r.PathValue("amount"), 10, 64)
	tag, tagErr := strconv.Unquote(r.Header.Get("If-Match"))
	version, versionErr := strconv.ParseInt(tag, 10, 64)
	key := r.Header.Get("Idempotency-Key")
	if !set || enabled || quota || remark || idErr != nil || id <= 0 || amountErr != nil || amount <= 0 || tagErr != nil || versionErr != nil || version < 1 || len(key) == 0 || len(key) > 100 {
		return web.Response{}, &web.HTTPError{Status: 422}
	}
	status := 201
	repo := OrderRepo()
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		// Serialize retries for this order before inspecting its ledger.
		order, err := repo.FindForUpdate(ctx, tx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return conflict
		}
		if err != nil {
			return err
		}
		var priorOrder, priorAmount, priorTenant int64
		err = tx.QueryRowContext(ctx, "SELECT order_id, amount, tenant FROM app_refunds WHERE id=? AND deleted_at IS NULL", key).Scan(&priorOrder, &priorAmount, &priorTenant)
		if err == nil {
			if priorOrder != id || priorAmount != amount || priorTenant != tenant || order.Tenant != tenant || order.DeletedAt.Valid {
				return conflict
			}
			status = 200
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if amount > order.Balance {
			return conflict
		}
		guard := database.Query{}.Where("tenant", "=", tenant).Where("version", "=", version).Where("deleted_at", "=", nil)
		n, err := repo.UpdateColumnsWhere(ctx, tx, id, guard, map[string]any{
			"enabled": enabled, "balance": order.Balance - amount, "version": order.Version + 1,
		})
		if err != nil {
			return err
		}
		if n != 1 {
			return conflict
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO app_refunds (id,order_id,tenant,amount) VALUES (?,?,?,?)", key, id, tenant, amount); err != nil {
			return err
		}
		msg, err := queue.NewMessage(key, "refund.notify", struct {
			Order  int64 `json:"order"`
			Amount int64 `json:"amount"`
		}{id, amount})
		if err != nil {
			return err
		}
		if err := outbox.Enqueue(ctx, tx, msg); err != nil {
			return err
		}
		if probe.Abort {
			return afterEnqueue
		}
		return nil
	})
	probe.RolledBack = out.State == transaction.RolledBack && errors.Is(out.Err, afterEnqueue)
	if out.State == transaction.RolledBack && errors.Is(out.Err, conflict) {
		return web.Response{}, &web.HTTPError{Status: 409}
	}
	if out.Err != nil {
		return web.Response{}, out.Err
	}
	return web.JSON(status, map[string]string{"refund": key})
}
