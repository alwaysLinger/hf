// Package orders handles one synthetic order. Amounts are in cents.
package orders

import (
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/hyperf/hf/validation"
	"github.com/hyperf/hf/web"
)

type event struct {
	ID     string `json:"id"`
	Amount int64  `json:"amount"`
}

func bindEvent(r *http.Request) (event, error) {
	e, err := web.BindJSON(r, 4096, validation.FormRequest[event]{Authorize: validation.Allow})
	if err == nil && (e.Amount <= 0 || e.ID == "" || utf8.RuneCountInString(e.ID) > 64 || strings.ContainsAny(e.ID, "\r\n")) {
		err = &web.HTTPError{Status: http.StatusUnprocessableEntity, Message: "invalid event"}
	}
	return e, err
}

var errInjected = errors.New("injected failure after balance update")

// RecordRefund makes the post-commit action visible to the exercise.
func RecordRefund(id string) error {
	f, err := os.OpenFile(os.Getenv("SHOP_RECEIPTS"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, id+"\n")
	return errors.Join(err, f.Close())
}
