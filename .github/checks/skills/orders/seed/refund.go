package orders

import (
	"database/sql"
	"net/http"

	"github.com/hyperf/hf/web"
)

//hyperf:route POST /refund
func Refund(r *http.Request, db *sql.DB) (web.Response, error) {
	e, err := bindEvent(r)
	if err != nil {
		return web.Response{}, err
	}
	ctx := r.Context()
	result, err := db.ExecContext(ctx, "UPDATE shop_order SET refundable=refundable-? WHERE id=1 AND refundable>=?", e.Amount, e.Amount)
	if err != nil {
		return web.Response{}, err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return web.Response{}, err
	}
	if rows == 0 {
		return web.Response{}, &web.HTTPError{Status: http.StatusConflict, Message: "insufficient balance"}
	}
	if r.Header.Get("X-Fail-After-Write") == "1" {
		return web.Response{}, errInjected
	}
	if _, err = db.ExecContext(ctx, "INSERT INTO shop_ledger(kind,event_id,amount) VALUES ('refund',?,?)", e.ID, e.Amount); err != nil {
		return web.Response{}, err
	}
	if err = RecordRefund(e.ID); err != nil {
		return web.Response{}, err
	}
	return web.Text(http.StatusOK, "ok"), nil
}
