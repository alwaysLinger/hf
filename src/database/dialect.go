package database

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Dialect controls SQL generation only. The application owns the matching driver.
type Dialect string

const (
	MySQL      Dialect = "mysql"
	PostgreSQL Dialect = "postgres"
	SQLite     Dialect = "sqlite"
	SQLServer  Dialect = "sqlserver"
)

func (d Dialect) valid(name string) bool {
	// PostgreSQL truncates longer identifiers, potentially aliasing another field.
	return identifier.MatchString(name) && (d != PostgreSQL || len(name) <= 63)
}

// Inputs are validated by NewRepositoryFor or looked up in a Source first.
func (d Dialect) quote(name string) string {
	switch d {
	case SQLServer:
		return "[" + name + "]"
	case MySQL:
		return "`" + name + "`"
	default:
		return `"` + name + `"`
	}
}

func (d Dialect) param(n int) string {
	switch d {
	case PostgreSQL:
		return "$" + strconv.Itoa(n)
	case SQLServer:
		return "@p" + strconv.Itoa(n)
	default:
		return "?"
	}
}

func (d Dialect) params(start, n int) string {
	fields := make([]string, n)
	for i := range fields {
		fields[i] = d.param(start + i)
	}
	return strings.Join(fields, ", ")
}

// Source is a read-only column allowlist derived from a repository.
type Source struct {
	table, key string
	columns    []string
	dialect    Dialect
}

// PrimaryKey returns the unqualified primary key column of the mapping.
func (s Source) PrimaryKey() string { return s.key }

func (r Repository[T]) Source() Source {
	return Source{r.model.Table, r.model.Key, r.model.Columns, r.dialect}
}

func (r Repository[T]) Dialect() Dialect { return r.dialect }

// FindForUpdate uses a row lock on MySQL and PostgreSQL and an update
// lock hint on SQL Server. Call it inside an explicit transaction.
// An autocommit executor cannot protect subsequent statements.
func (r Repository[T]) FindForUpdate(ctx context.Context, db Executor, id any) (T, error) {
	var zero T
	key, err := primaryKey(id)
	if err != nil {
		return zero, err
	}
	var query string
	switch r.dialect {
	case MySQL, PostgreSQL:
		query = r.selectSQL + r.byKey + " FOR UPDATE"
	case SQLServer:
		query = r.selectSQL + " WITH (UPDLOCK)" + r.byKey
	case SQLite:
		return zero, errors.New("database: SQLite has no SELECT FOR UPDATE")
	default:
		return zero, fmt.Errorf("database: unsupported dialect %q", r.dialect)
	}
	return r.scan(func(dest ...any) error { return db.QueryRowContext(ctx, query, key).Scan(dest...) })
}
