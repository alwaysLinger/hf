package orders

import (
	"database/sql"
	"net/http"

	"github.com/hyperf/hf/web"
)

//hyperf:route POST /payment
func Payment(r *http.Request, db *sql.DB) (web.Response, error) {
	e, err := bindEvent(r)
	if err != nil {
		return web.Response{}, err
	}
	ctx := r.Context()
	if _, err = db.ExecContext(ctx, "INSERT IGNORE INTO shop_ledger(kind,event_id,amount) VALUES ('payment',?,?)", e.ID, e.Amount); err != nil {
		return web.Response{}, err
	}
	if _, err = db.ExecContext(ctx, "UPDATE shop_order SET paid=paid+? WHERE id=1", e.Amount); err != nil {
		return web.Response{}, err
	}
	return web.Text(http.StatusOK, "ok"), nil
}
