package database

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

// columnValue resolves driver.Valuer before comparison. Keep the resolved
// value for binding and detach byte slices owned by the caller.
func columnValue(v any) (any, error) {
	value, err := parameter(v)
	if err != nil {
		return nil, err
	}
	// The MySQL driver can bind a uint64 above math.MaxInt64.
	if _, ok := value.(uint64); ok {
		return value, nil
	}
	value, err = driver.DefaultParameterConverter.ConvertValue(value)
	if err != nil {
		return nil, err
	}
	if b, ok := value.([]byte); ok {
		return slices.Clone(b), nil
	}
	return value, nil
}

func sameColumn(a, b any) bool {
	if t, ok := a.(time.Time); ok {
		u, ok := b.(time.Time)
		return ok && t.Equal(u)
	}
	return reflect.DeepEqual(a, b)
}

// Diff returns changed, non-key SQL values. Callers must keep independent
// copies of mutable fields in the original and edited models.
func (r Repository[T]) Diff(original, current T) (map[string]any, error) {
	if r.model.Values == nil {
		return nil, errors.New("database: missing model mapping")
	}
	before := r.model.Values(original)
	if len(before) != len(r.model.Columns) {
		return nil, errors.New("database: incorrect model value count")
	}
	values := make([]any, len(before))
	for i, v := range before {
		value, err := columnValue(v)
		if err != nil {
			return nil, fmt.Errorf("database: %s: %w", r.model.Columns[i], err)
		}
		values[i] = value
	}
	after := r.model.Values(current)
	if len(after) != len(r.model.Columns) {
		return nil, errors.New("database: incorrect model value count")
	}
	delta := make(map[string]any)
	for i, v := range after {
		value, err := columnValue(v)
		if err != nil {
			return nil, fmt.Errorf("database: %s: %w", r.model.Columns[i], err)
		}
		if !sameColumn(values[i], value) {
			delta[r.model.Columns[i]] = value
		}
	}
	return delta, nil
}

// UpdateColumns writes an explicit nonempty subset of non-key columns in
// mapping order. As with Update, this low-level method does not run ORM events.
func (r Repository[T]) UpdateColumns(ctx context.Context, db Executor, id any, changes map[string]any) (int64, error) {
	return r.updateColumns(ctx, db, id, Query{}, changes)
}

// UpdateColumnsWhere adds nonempty Where or WhereIn conditions to the primary
// key in the same UPDATE. Joins, subqueries, ordering and paging are rejected.
// The caller supplies both the expected version and its replacement when
// using optimistic concurrency. As with UpdateColumns, no ORM events run and
// the driver may report zero affected rows for a matched but unchanged row.
func (r Repository[T]) UpdateColumnsWhere(ctx context.Context, db Executor, id any, where Query, changes map[string]any) (int64, error) {
	if len(where.filters) == 0 || len(where.joins) != 0 || where.ordered || where.paged {
		return 0, errors.New("database: conditional update requires single-table filters without ordering or paging")
	}
	for _, p := range where.filters {
		if p.sub != nil {
			return 0, errors.New("database: conditional update does not support subqueries")
		}
	}
	return r.updateColumns(ctx, db, id, where, changes)
}

func (r Repository[T]) updateColumns(ctx context.Context, db Executor, id any, where Query, changes map[string]any) (int64, error) {
	if len(changes) == 0 {
		return 0, errors.New("database: no columns to update")
	}
	key, err := primaryKey(id)
	if err != nil {
		return 0, err
	}
	for name := range changes {
		if !slices.Contains(r.model.Columns, name) {
			return 0, fmt.Errorf("database: column %q is not writable", name)
		}
	}
	setters := make([]string, 0, len(changes))
	d := r.dialect
	c := compiler{dialect: d, args: make([]any, 0, len(changes)+1+len(where.filters))}
	for _, name := range r.model.Columns {
		v, ok := changes[name]
		if !ok {
			continue
		}
		value, err := columnValue(v)
		if err != nil {
			return 0, fmt.Errorf("database: %s: %w", name, err)
		}
		setters = append(setters, d.quote(name)+" = "+c.bind(value))
	}
	predicates := []string{d.quote(r.model.Key) + " = " + c.bind(key)}
	sources := scope{r.Source()}
	for _, p := range where.filters {
		name, err := sources.column(p.name)
		if err != nil {
			return 0, err
		}
		clause, err := c.condition(name, p, 0)
		if err != nil {
			return 0, err
		}
		predicates = append(predicates, clause)
	}
	query := "UPDATE " + d.quote(r.model.Table) + " SET " + strings.Join(setters, ", ") + " WHERE " + strings.Join(predicates, " AND ")
	return affected(db.ExecContext(ctx, query, c.args...))
}
