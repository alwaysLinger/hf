//go:build negative

package badtype

import (
	"context"
	"database/sql"
)

func Write(ctx context.Context, tx *sql.Tx)   {}
func Mistake(ctx context.Context, db *sql.DB) { Write(ctx, db) }
