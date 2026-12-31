package orders

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/web"
)

//hyperf:route POST /payment
func Payment(r *http.Request, db *sql.DB) (web.Response, error) {
	e, err := bindEvent(r)
	if err != nil {
		return web.Response{}, err
	}
	ctx := r.Context()
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		// All writers lock this order before inspecting its durable event history.
		var orderID, amount int64
		if err := tx.QueryRowContext(ctx, "SELECT id FROM shop_order WHERE id=1 FOR UPDATE").Scan(&orderID); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx, "SELECT amount FROM shop_ledger WHERE kind='payment' AND event_id=?", e.ID).Scan(&amount)
		switch {
		case err == nil && amount != e.Amount:
			return &web.HTTPError{Status: http.StatusConflict, Message: "payment amount mismatch"}
		case err == nil:
			return nil
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO shop_ledger(kind,event_id,amount) VALUES ('payment',?,?)", e.ID, e.Amount); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE shop_order SET paid=paid+? WHERE id=?", e.Amount, orderID)
		return err
	})
	if out.Err != nil {
		return web.Response{}, out.Err
	}
	return web.Text(http.StatusOK, "ok"), nil
}
