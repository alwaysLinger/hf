// Package data preserves the historical order interoperability API and
// forwards transaction calls. The full module includes the local MySQL
// and Redis fixtures. Use data/transaction for driver-independent code.
package data

import (
	"context"
	"database/sql"

	"github.com/hyperf/hf/data/transaction"
)

type (
	State   = transaction.State
	Outcome = transaction.Outcome
	Hook    = transaction.Hook
	Scope   = transaction.Scope
)

const (
	NotStarted = transaction.NotStarted
	RolledBack = transaction.RolledBack
	Committed  = transaction.Committed
	Unknown    = transaction.Unknown
)

// Within preserves existing callbacks, including database and ORM scopes.
func Within(c context.Context, db *sql.DB, fn func(*Scope) error) Outcome {
	return transaction.Within(c, db, fn)
}
