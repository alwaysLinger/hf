// Package boundary models a DAL that chooses a transaction carried in context,
// falling back to the DB pool otherwise. No dependency on a particular framework.
package boundary

import (
	"context"
	"database/sql"
	"errors"
	_ "github.com/mattn/go-sqlite3"
)

type txKey struct{}

var abort = errors.New("deliberate rollback")

func add(ctx context.Context, db *sql.DB, q string) error {
	if tx, ok := ctx.Value(txKey{}).(*sql.Tx); ok {
		_, e := tx.ExecContext(ctx, q)
		return e
	}
	_, e := db.ExecContext(ctx, q)
	return e
}
func run(ctx context.Context, db *sql.DB, f func(context.Context) error) error {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = f(context.WithValue(ctx, txKey{}, tx)); e != nil {
		return e
	}
	return abort
}

const a = "INSERT INTO leads(id) VALUES (1)"
const b = "INSERT INTO outbox(id) VALUES (1)"

func Correct(ctx context.Context, db *sql.DB) error {
	return run(ctx, db, func(txCtx context.Context) error {
		if e := add(txCtx, db, a); e != nil {
			return e
		}
		return add(txCtx, db, b)
	})
}
func WrongFirst(ctx context.Context, db *sql.DB) error {
	return run(ctx, db, func(txCtx context.Context) error {
		if e := add(ctx, db, a); e != nil {
			return e
		}
		return add(txCtx, db, b)
	})
}
func WrongSecond(ctx context.Context, db *sql.DB) error {
	return run(ctx, db, func(txCtx context.Context) error {
		if e := add(txCtx, db, a); e != nil {
			return e
		}
		return add(ctx, db, b)
	})
}

// A small type boundary is enough for a repository operation known to require a transaction.
func write(ctx context.Context, tx *sql.Tx, q string) error {
	_, err := tx.ExecContext(ctx, q)
	return err
}
func Typed(ctx context.Context, db *sql.DB) error {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = write(ctx, tx, a); e != nil {
		return e
	}
	if e = write(ctx, tx, b); e != nil {
		return e
	}
	return abort
}
