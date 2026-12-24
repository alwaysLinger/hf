package database

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

type predicate struct {
	name, operator string
	args           []any
	in             bool
}

// Query is an immutable conjunction. Use a zero value or explicitly set Page.
// List uses at most 100 rows by default and sorts by the primary key.
type Query struct {
	filters              []predicate
	order                string
	desc, ordered, paged bool
	limit, offset        int
}

func (q Query) with(p predicate) Query {
	q.filters = append(slices.Clip(q.filters), p)
	return q
}

// Where accepts =, !=, <, <=, > and >=. Comparing to nil uses IS [NOT] NULL.
func (q Query) Where(column, operator string, value any) Query {
	return q.with(predicate{name: column, operator: operator, args: []any{value}})
}

// WhereIn with no arguments matches no rows.
func (q Query) WhereIn(column string, values ...any) Query {
	return q.with(predicate{name: column, in: true, args: slices.Clone(values)})
}

// OrderBy sets the primary ordering, using the key as the final tie-breaker.
func (q Query) OrderBy(column string, descending bool) Query {
	q.order, q.desc, q.ordered = column, descending, true
	return q
}

// Page sets a limit of 1 to 1000 rows and an offset starting at zero.
func (q Query) Page(limit, offset int) Query {
	q.limit, q.offset, q.paged = limit, offset, true
	return q
}

func placeholders(n int) string { return strings.Repeat("?, ", n-1) + "?" }

func (r Repository[T]) listSQL(q Query) (string, []any, error) {
	if !q.paged {
		q.limit = 100
	}
	if q.limit < 1 || q.limit > 1000 || q.offset < 0 {
		return "", nil, errors.New("database: invalid page")
	}
	known := func(name string) bool { return name == r.model.Key || slices.Contains(r.model.Columns, name) }
	var clauses []string
	var args []any
	for _, p := range q.filters {
		if !known(p.name) {
			return "", nil, fmt.Errorf("database: unknown filter column %q", p.name)
		}
		name := quote(p.name)
		if p.in {
			if len(p.args) == 0 {
				clauses = append(clauses, "1 = 0")
				continue
			}
			clauses = append(clauses, name+" IN ("+placeholders(len(p.args))+")")
			for _, arg := range p.args {
				value, err := parameter(arg)
				if err != nil {
					return "", nil, err
				}
				args = append(args, value)
			}
			continue
		}
		switch p.operator {
		case "=", "!=", ">", "<", ">=", "<=":
			value, err := parameter(p.args[0])
			if err != nil {
				return "", nil, err
			}
			if value == nil {
				switch p.operator {
				case "=":
					clauses = append(clauses, name+" IS NULL")
				case "!=":
					clauses = append(clauses, name+" IS NOT NULL")
				default:
					return "", nil, errors.New("database: invalid NULL comparison")
				}
				continue
			}
			clauses = append(clauses, name+" "+p.operator+" ?")
			args = append(args, value)
		default:
			return "", nil, errors.New("database: invalid comparison")
		}
	}
	query := r.selectSQL
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	if !q.ordered {
		q.order = r.model.Key
	}
	if !known(q.order) {
		return "", nil, errors.New("database: unknown order column")
	}
	query += " ORDER BY " + quote(q.order)
	if q.desc {
		query += " DESC"
	}
	if q.order != r.model.Key {
		query += ", " + quote(r.model.Key)
	}
	return query + " LIMIT ? OFFSET ?", append(args, q.limit, q.offset), nil
}

// List validates the filter and order columns against the mapping before I/O.
func (r Repository[T]) List(ctx context.Context, db Executor, q Query) (items []T, err error) {
	query, args, err := r.listSQL(q)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items = make([]T, 0)
	for rows.Next() {
		v, err := r.scan(rows.Scan)
		if err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}
