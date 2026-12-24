// Package database provides explicit model mappings and parameterized queries.
// Migrate and Rollback target MySQL. Use MigrateFor and RollbackFor for other supported dialects.
package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/huangdijia/hyperf-go/src/data"
)

// Database borrows the caller's pool. The caller retains responsibility for Close.
type Database struct{ *sql.DB }

func New(db *sql.DB) (*Database, error) {
	if db == nil {
		return nil, errors.New("database: missing pool")
	}
	return &Database{db}, nil
}

// Within reuses the kernel's savepoint and after-commit semantics.
func (d *Database) Within(ctx context.Context, fn func(*data.Scope) error) data.Outcome {
	return data.Within(ctx, d.DB, fn)
}

// Executor is implemented by *sql.DB, *sql.Tx, *sql.Conn and *data.Scope.
type Executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Model maps one explicit primary key and the remaining columns in declaration
// order. Values does not include the key. Dest returns the key destination first.
type Model[T any] struct {
	Table   string
	Key     string
	Columns []string
	Values  func(T) []any
	Dest    func(*T) []any
}

// Repository holds a read-only mapping. Callbacks must be concurrency safe.
type Repository[T any] struct {
	model                                    Model[T]
	dialect                                  Dialect
	insert, update, remove, selectSQL, byKey string
}

var identifier = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,63}$")

func quote(name string) string { return MySQL.quote(name) }

func NewRepository[T any](m Model[T]) (Repository[T], error) {
	return NewRepositoryFor(MySQL, m)
}

// NewRepositoryFor validates an explicit mapping and compiles its CRUD statements.
func NewRepositoryFor[T any](dialect Dialect, m Model[T]) (Repository[T], error) {
	var r Repository[T]
	switch dialect {
	case MySQL, PostgreSQL, SQLite, SQLServer:
	default:
		return r, fmt.Errorf("database: unsupported dialect %q", dialect)
	}
	if !dialect.valid(m.Table) || m.Values == nil || m.Dest == nil || len(m.Columns) == 0 {
		return r, errors.New("database: incomplete or invalid model mapping")
	}
	columns := append([]string{m.Key}, m.Columns...)
	m.Columns = columns[1:]
	names := make([]string, len(columns))
	setters := make([]string, len(m.Columns))
	seen := make(map[string]bool)
	for i, col := range columns {
		key := strings.ToLower(col)
		if !dialect.valid(col) || seen[key] {
			return r, fmt.Errorf("database: invalid or duplicate column %q", col)
		}
		seen[key] = true
		names[i] = dialect.quote(col)
		if i > 0 {
			setters[i-1] = names[i] + " = " + dialect.param(i)
		}
	}
	list, table := strings.Join(names, ", "), dialect.quote(m.Table)
	r.model, r.dialect = m, dialect
	keyMatch := " WHERE " + names[0] + " = "
	r.byKey = keyMatch + dialect.param(1)
	r.selectSQL = "SELECT " + list + " FROM " + table
	r.insert = "INSERT INTO " + table + " (" + list + ") VALUES (" + dialect.params(1, len(names)) + ")"
	r.update = "UPDATE " + table + " SET " + strings.Join(setters, ", ") + keyMatch + dialect.param(len(names))
	r.remove = "DELETE FROM " + table + r.byKey
	return r, nil
}

// Resolve nullable key and predicate parameters before choosing SQL. Bind
// the resolved value so the driver cannot evaluate a stateful Valuer again.
// MySQL also accepts unsigned 64-bit values above math.MaxInt64.
func parameter(v any) (any, error) {
	seen := map[any]bool{}
	for v != nil {
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Pointer && rv.IsNil() {
			return nil, nil
		}
		if valuer, ok := v.(driver.Valuer); ok {
			result, err := valuer.Value()
			if err != nil {
				return nil, fmt.Errorf("database: value conversion: %w", err)
			}
			if _, unsigned := result.(uint64); !unsigned && !driver.IsValue(result) {
				return nil, fmt.Errorf("database: invalid driver value %T", result)
			}
			if b, ok := result.([]byte); ok && b == nil {
				return nil, nil
			}
			return result, nil
		}
		if rv.Kind() != reflect.Pointer {
			if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 && rv.IsNil() {
				return nil, nil
			}
			break
		}
		if seen[v] {
			return nil, errors.New("database: cyclic parameter")
		}
		seen[v] = true
		v = rv.Elem().Interface()
	}
	return v, nil
}

func primaryKey(id any) (any, error) {
	key, err := parameter(id)
	if err == nil && key == nil {
		return nil, errors.New("database: missing primary key")
	}
	return key, err
}

func (r Repository[T]) args(id any, value T, insert bool) ([]any, error) {
	id, err := primaryKey(id)
	if err != nil {
		return nil, err
	}
	vals := r.model.Values(value)
	if len(vals) != len(r.model.Columns) {
		return nil, errors.New("database: incorrect model value count")
	}
	if insert {
		return append([]any{id}, vals...), nil
	}
	// Do not write into storage owned by Values.
	return append(vals[:len(vals):len(vals)], id), nil
}

func (r Repository[T]) Insert(ctx context.Context, db Executor, id any, v T) error {
	args, err := r.args(id, v, true)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, r.insert, args...)
	return err
}

func (r Repository[T]) scan(read func(...any) error) (T, error) {
	var v T
	dest := r.model.Dest(&v)
	if len(dest) != 1+len(r.model.Columns) {
		return v, errors.New("database: incorrect model destination count")
	}
	if err := read(dest...); err != nil {
		var zero T
		return zero, err
	}
	return v, nil
}

// Find returns sql.ErrNoRows for a missing key.
func (r Repository[T]) Find(ctx context.Context, db Executor, id any) (T, error) {
	id, err := primaryKey(id)
	if err != nil {
		var zero T
		return zero, err
	}
	return r.scan(func(dest ...any) error { return db.QueryRowContext(ctx, r.selectSQL+r.byKey, id).Scan(dest...) })
}

func affected(res sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Update sets all non-key columns, including zero values. The affected count
// follows driver semantics and can be zero for an unchanged row.
func (r Repository[T]) Update(ctx context.Context, db Executor, id any, v T) (int64, error) {
	args, err := r.args(id, v, false)
	if err != nil {
		return 0, err
	}
	return affected(db.ExecContext(ctx, r.update, args...))
}

func (r Repository[T]) Delete(ctx context.Context, db Executor, id any) (int64, error) {
	id, err := primaryKey(id)
	if err != nil {
		return 0, err
	}
	return affected(db.ExecContext(ctx, r.remove, id))
}
