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
	sub            *subquery
}

// Query is an immutable conjunction. Use a zero value or explicitly set Page.
// List uses at most 100 rows by default and sorts by the primary key.
type Query struct {
	filters              []predicate
	joins                []join
	order                string
	desc, ordered, paged bool
	limit, offset        int
}

// filtersOnly excludes operations that could change the row set or order
// outside a single table. An empty query also satisfies this constraint.
func (q Query) filtersOnly() bool {
	if q.ordered || q.paged || len(q.joins) != 0 {
		return false
	}
	for _, p := range q.filters {
		if p.sub != nil {
			return false
		}
	}
	return true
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

// Join adds an inner equality join. The left column may reference an
// earlier join by table.column. The right column belongs to other.
func (q Query) Join(other Source, left, right string) Query {
	q.joins = append(slices.Clip(q.joins), join{other, left, right, false})
	return q
}

// LeftJoin preserves rows without a match. List still projects only the base model.
func (q Query) LeftJoin(other Source, left, right string) Query {
	q.joins = append(slices.Clip(q.joins), join{other, left, right, true})
	return q
}

// WhereInQuery filters by a single mapped column from an unordered, unpaged query.
func (q Query) WhereInQuery(column string, other Source, selected string, sub Query) Query {
	return q.with(predicate{name: column, sub: &subquery{other, selected, sub}})
}

type join struct {
	source      Source
	left, right string
	outer       bool
}
type subquery struct {
	source   Source
	selected string
	filter   Query
}

// HasColumn checks a single unqualified name, including the primary key.
func (s Source) HasColumn(name string) bool {
	return name != "" && (name == s.key || slices.Contains(s.columns, name))
}

type scope []Source

// Resolve identifiers from mapped columns, never from arbitrary SQL text.
func (sources scope) column(ref string) (string, error) {
	table, name, qualified := strings.Cut(ref, ".")
	if !qualified {
		table, name = sources[0].table, ref
	}
	for _, s := range sources {
		if s.table == table && s.HasColumn(name) {
			if len(sources) == 1 {
				return s.dialect.quote(name), nil
			}
			return s.dialect.quote(table) + "." + s.dialect.quote(name), nil
		}
	}
	return "", fmt.Errorf("database: unknown column %q", ref)
}

type compiler struct {
	dialect Dialect
	args    []any
}

func (c *compiler) bind(value any) string {
	c.args = append(c.args, value)
	return c.dialect.param(len(c.args))
}

// A single compiler numbers all parameters, including nested subqueries.
func (c *compiler) from(base Source, q Query, depth int) (string, scope, error) {
	if depth > 8 {
		return "", nil, errors.New("database: subquery nesting exceeds eight levels")
	}
	if base.table == "" || base.dialect != c.dialect {
		return "", nil, errors.New("database: invalid source or mixed dialects")
	}
	sources := scope{base}
	var b strings.Builder
	b.WriteString(" FROM " + c.dialect.quote(base.table))
	for _, j := range q.joins {
		if j.source.dialect != c.dialect || !j.source.HasColumn(j.right) {
			return "", nil, errors.New("database: incompatible join target")
		}
		for _, s := range sources {
			if strings.EqualFold(s.table, j.source.table) {
				return "", nil, errors.New("database: duplicate join table")
			}
		}
		// Resolve left before adding the new source to prohibit forward references.
		left, err := sources.column(j.left)
		if err != nil {
			return "", nil, err
		}
		if len(sources) == 1 {
			left = c.dialect.quote(base.table) + "." + left
		}
		table := c.dialect.quote(j.source.table)
		if j.outer {
			b.WriteString(" LEFT")
		} else {
			b.WriteString(" INNER")
		}
		b.WriteString(" JOIN " + table + " ON " + left + " = " + table + "." + c.dialect.quote(j.right))
		sources = append(sources, j.source)
	}
	for i, p := range q.filters {
		name, err := sources.column(p.name)
		if err != nil {
			return "", nil, err
		}
		if i == 0 {
			b.WriteString(" WHERE ")
		} else {
			b.WriteString(" AND ")
		}
		clause, err := c.condition(name, p, depth)
		if err != nil {
			return "", nil, err
		}
		b.WriteString(clause)
	}
	return b.String(), sources, nil
}

func (c *compiler) condition(name string, p predicate, depth int) (string, error) {
	if sub := p.sub; sub != nil {
		if sub.filter.ordered || sub.filter.paged {
			return "", errors.New("database: ordered or paged IN subquery")
		}
		from, scope, err := c.from(sub.source, sub.filter, depth+1)
		if err != nil {
			return "", err
		}
		selected, err := scope.column(sub.selected)
		if err != nil {
			return "", err
		}
		return name + " IN (SELECT " + selected + from + ")", nil
	}
	if p.in {
		if len(p.args) == 0 {
			return "1 = 0", nil
		}
		slots := c.dialect.params(len(c.args)+1, len(p.args))
		for _, arg := range p.args {
			value, err := parameter(arg)
			if err != nil {
				return "", err
			}
			c.args = append(c.args, value)
		}
		return name + " IN (" + slots + ")", nil
	}
	switch p.operator {
	case "=", "!=", ">", "<", ">=", "<=":
	default:
		return "", errors.New("database: invalid comparison")
	}
	value, err := parameter(p.args[0])
	if err != nil {
		return "", err
	}
	if value == nil {
		switch p.operator {
		case "=":
			return name + " IS NULL", nil
		case "!=":
			return name + " IS NOT NULL", nil
		default:
			return "", errors.New("database: invalid NULL comparison")
		}
	}
	return name + " " + p.operator + " " + c.bind(value), nil
}

// SelectSQL returns the parameterized SELECT and its arguments without executing it.
func (r Repository[T]) SelectSQL(q Query) (string, []any, error) {
	return r.listSQL(q)
}

func (r Repository[T]) listSQL(q Query) (string, []any, error) {
	st, err := r.pageSQL(q)
	if err != nil {
		return "", nil, err
	}
	return st.query, st.args, nil
}

type pagePlan struct {
	query, count string
	args         []any
}

func (r Repository[T]) pageSQL(q Query) (pagePlan, error) {
	if !q.paged {
		q.limit = 100
	}
	if q.limit < 1 || q.limit > 1000 || q.offset < 0 {
		return pagePlan{}, errors.New("database: invalid page")
	}
	c := compiler{dialect: r.dialect}
	from, sources, err := c.from(r.Source(), q, 0)
	if err != nil {
		return pagePlan{}, err
	}
	key, _ := sources.column(r.model.Key)
	order := key
	if q.ordered {
		order, err = sources.column(q.order)
		if err != nil {
			return pagePlan{}, err
		}
	}
	selected := []string{key}
	for _, column := range r.model.Columns {
		col, _ := sources.column(column)
		selected = append(selected, col)
	}
	sql := "SELECT " + strings.Join(selected, ", ") + from + " ORDER BY " + order
	if q.desc {
		sql += " DESC"
	}
	if order != key {
		sql += ", " + key
	}
	for _, j := range q.joins {
		tie := r.dialect.quote(j.source.table) + "." + r.dialect.quote(j.source.key)
		if tie != order {
			sql += ", " + tie
		}
	}
	if r.dialect == SQLServer {
		sql += " OFFSET " + c.bind(q.offset) + " ROWS FETCH NEXT " + c.bind(q.limit) + " ROWS ONLY"
	} else {
		sql += " LIMIT " + c.bind(q.limit) + " OFFSET " + c.bind(q.offset)
	}
	return pagePlan{sql, "SELECT " + r.dialect.countFunction() + "(*)" + from, c.args}, nil
}

func (d Dialect) countFunction() string {
	if d == SQLServer {
		return "COUNT_BIG"
	}
	return "COUNT"
}

// GroupKeysSQL selects one row per distinct value of a mapped column,
// optionally followed by the number of matching rows. Only Where and WhereIn
// filters are accepted. No ordering, pagination or default limit is applied.
func (s Source) GroupKeysSQL(q Query, column string, withCount bool) (string, []any, error) {
	if !q.filtersOnly() {
		return "", nil, errors.New("database: grouping accepts only Where and WhereIn")
	}
	c := compiler{dialect: s.dialect}
	from, sources, err := c.from(s, q, 0)
	if err != nil {
		return "", nil, err
	}
	key, err := sources.column(column)
	if err != nil {
		return "", nil, err
	}
	projection := key
	if withCount {
		projection += ", " + s.dialect.countFunction() + "(*)"
	}
	return "SELECT " + projection + from + " GROUP BY " + key, c.args, nil
}

// Aggregate reduces all matching rows before ordering and paging. dest follows
// sql.Row.Scan; use a nullable destination for empty SUM/MIN/MAX/AVG results.
func (r Repository[T]) Aggregate(ctx context.Context, db Executor, q Query, op, column string, dest any) error {
	op = strings.ToUpper(op)
	switch op {
	case "SUM", "COUNT", "AVG", "MIN", "MAX":
	default:
		return errors.New("database: unsupported aggregate")
	}
	c := compiler{dialect: r.dialect}
	from, sources, err := c.from(r.Source(), q, 0)
	if err != nil {
		return err
	}
	if op != "COUNT" || column != "*" {
		column, err = sources.column(column)
		if err != nil {
			return err
		}
	}
	if op == "COUNT" {
		op = r.dialect.countFunction()
	}
	return db.QueryRowContext(ctx, "SELECT "+op+"("+column+")"+from, c.args...).Scan(dest)
}

func (r Repository[T]) Count(ctx context.Context, db Executor, q Query) (int64, error) {
	var n int64
	err := r.Aggregate(ctx, db, q, "COUNT", "*", &n)
	return n, err
}

// Paginate executes a count and a page query with the same bound filters.
// Pass a transaction with snapshot isolation if the two reads must agree.
func (r Repository[T]) Paginate(ctx context.Context, db Executor, q Query) ([]T, int64, error) {
	st, err := r.pageSQL(q)
	if err != nil {
		return nil, 0, err
	}
	var n int64
	if err = db.QueryRowContext(ctx, st.count, st.args[:len(st.args)-2]...).Scan(&n); err != nil {
		return nil, 0, err
	}
	items, err := r.list(ctx, db, st.query, st.args)
	if err != nil {
		return nil, 0, err
	}
	return items, n, nil
}

// List validates the filter and order columns against the mapping before I/O.
func (r Repository[T]) List(ctx context.Context, db Executor, q Query) (items []T, err error) {
	query, args, err := r.listSQL(q)
	if err != nil {
		return nil, err
	}
	return r.list(ctx, db, query, args)
}

func (r Repository[T]) list(ctx context.Context, db Executor, query string, args []any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]T, 0)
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
