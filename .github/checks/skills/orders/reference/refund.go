package orders

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/web"
)

//hyperf:route POST /refund
func Refund(r *http.Request, db *sql.DB) (web.Response, error) {
	e, err := bindEvent(r)
	if err != nil {
		return web.Response{}, err
	}
	ctx := r.Context()
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		result, err := tx.ExecContext(ctx, "UPDATE shop_order SET refundable=refundable-? WHERE id=1 AND refundable>=?", e.Amount, e.Amount)
		if err != nil {
			return err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rows == 0 {
			return &web.HTTPError{Status: http.StatusConflict, Message: "insufficient balance"}
		}
		if r.Header.Get("X-Fail-After-Write") == "1" {
			return errInjected
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO shop_ledger(kind,event_id,amount) VALUES ('refund',?,?)", e.ID, e.Amount); err != nil {
			return err
		}
		tx.AfterCommit(func(context.Context) error { return RecordRefund(e.ID) })
		return nil
	})
	// A failed receipt can follow a successful commit. Never repeat the debit.
	if out.Err != nil {
		return web.Response{}, out.Err
	}
	return web.Text(http.StatusOK, "ok"), nil
}
