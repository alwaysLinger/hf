package database

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// Cursor is the exclusive boundary of a single-table query. Key is the primary
// key. Value is the order column value and is ignored for primary-key ordering.
type Cursor struct {
	Value any
	Key   any
}

// ChunkByID visits batches of 1..size rows in ascending primary-key order.
// The query may contain only Where and WhereIn filters. Size is 1..1000.
// Return false to stop or return an error to abort. Rows are closed and the
// next boundary is saved before visit, so it can edit the slice or delete
// processed rows. Never change the primary key of rows being traversed.
//
// Model.Dest must expose the actual, rebindable key as its first destination.
// Use a transaction with snapshot isolation if all reads must agree.
func (r Repository[T]) ChunkByID(ctx context.Context, db Executor, q Query, size int, visit func([]T) (bool, error)) error {
	if visit == nil {
		return errors.New("database: missing batch visitor")
	}
	if !q.filtersOnly() {
		return errors.New("database: ChunkByID accepts only Where and WhereIn")
	}
	var boundary *Cursor
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch, more, err := r.CursorPage(ctx, db, q, boundary, false, size)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			return ctx.Err()
		}
		if more {
			last := batch[len(batch)-1]
			dest := r.model.Dest(&last)
			if len(dest) != 1+len(r.model.Columns) {
				return errors.New("database: incorrect model destination count")
			}
			key, err := columnValue(dest[0])
			if err != nil {
				return err
			}
			if key == nil || (boundary != nil && sameColumn(key, boundary.Key)) {
				return errors.New("database: missing or repeated batch key")
			}
			boundary = &Cursor{Key: key}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		next, err := visit(batch)
		if err != nil {
			return err
		}
		if !more || !next {
			return ctx.Err()
		}
	}
}

// CursorPage reads up to limit rows and reports whether more exist in the
// requested direction. Pass the last row to advance, or the first to go back.
// The result always uses q's order. A nil boundary starts at either end.
// Rows with a NULL ordering value are excluded. Page and joins are unsupported.
func (r Repository[T]) CursorPage(ctx context.Context, db Executor, q Query, boundary *Cursor, before bool, limit int) ([]T, bool, error) {
	query, args, err := r.cursorSQL(q, boundary, before, limit)
	if err != nil {
		return nil, false, err
	}
	items, err := r.list(ctx, db, query, args)
	if err != nil {
		return nil, false, err
	}
	more := len(items) > limit
	if more {
		items = items[:limit:limit]
	}
	if before {
		slices.Reverse(items)
	}
	return items, more, nil
}

func (r Repository[T]) cursorSQL(q Query, boundary *Cursor, before bool, limit int) (string, []any, error) {
	if q.paged || len(q.joins) != 0 || limit < 1 || limit > 1000 {
		return "", nil, errors.New("database: cursor needs one table, no offset page and limit 1-1000")
	}
	source := r.Source()
	key := r.dialect.quote(r.model.Key)
	order := key
	if q.ordered {
		var err error
		sources := scope{source}
		order, err = sources.column(q.order)
		if err != nil {
			return "", nil, err
		}
		if order != key {
			q = q.Where(q.order, "!=", nil)
		}
	}
	c := compiler{dialect: r.dialect}
	from, _, err := c.from(source, q, 0)
	if err != nil {
		return "", nil, err
	}
	desc := q.desc != before
	op, direction := cursorOrder(desc)
	tieOp, tieDirection := cursorOrder(before)
	if boundary != nil {
		id, err := primaryKey(boundary.Key)
		if err != nil {
			return "", nil, err
		}
		if len(q.filters) == 0 {
			from += " WHERE "
		} else {
			from += " AND "
		}
		if order == key {
			from += key + op + c.bind(id)
		} else {
			value, err := parameter(boundary.Value)
			if err != nil {
				return "", nil, err
			}
			if value == nil {
				return "", nil, errors.New("database: missing cursor order value")
			}
			from += "(" + order + op + c.bind(value) + " OR (" + order + " = " + c.bind(value) + " AND " + key + tieOp + c.bind(id) + "))"
		}
	}
	fields, _, _ := strings.Cut(r.selectSQL, " FROM ")
	query := fields + from + " ORDER BY " + order + direction
	if order != key {
		query += ", " + key + tieDirection
	}
	if r.dialect == SQLServer {
		query += " OFFSET 0 ROWS FETCH NEXT " + c.bind(limit+1) + " ROWS ONLY"
	} else {
		query += " LIMIT " + c.bind(limit+1)
	}
	return query, c.args, nil
}

func cursorOrder(desc bool) (string, string) {
	if desc {
		return " < ", " DESC"
	}
	return " > ", " ASC"
}
