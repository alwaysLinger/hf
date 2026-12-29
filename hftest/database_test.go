package hftest

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"

	"github.com/hyperf/hf/database"
)

// Use database/sql for the actual QueryRow and Scan paths, with no global driver.
type countProbe struct {
	ctx context.Context
	err error
}

func (p *countProbe) Driver() driver.Driver                        { return nil }
func (p *countProbe) Connect(context.Context) (driver.Conn, error) { return p, nil }
func (p *countProbe) Close() error                                 { return nil }
func (p *countProbe) Begin() (driver.Tx, error)                    { return nil, driver.ErrSkip }
func (p *countProbe) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (p *countProbe) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if ctx != p.ctx || q != "SELECT COUNT(*) FROM `orders` WHERE `tenant` = ?" ||
		len(args) != 1 || args[0].Value != "secret-input" {
		return nil, errors.New("incorrect count query or context")
	}
	if p.err != nil {
		return nil, p.err
	}
	return &countRow{}, nil
}

type countRow struct{ done bool }

func (*countRow) Columns() []string { return []string{"count"} }
func (*countRow) Close() error      { return nil }
func (r *countRow) Next(dst []driver.Value) error {
	if r.done {
		return io.EOF
	}
	dst[0], r.done = int64(3), true
	return nil
}

func orderRepository(t *testing.T) database.Repository[string] {
	t.Helper()
	repo, err := database.NewRepository(database.Model[string]{
		Table: "orders", Key: "id", Columns: []string{"tenant"},
		Values: func(v string) []any { return []any{v} },
		Dest:   func(v *string) []any { return []any{new(int64), v} },
	})
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func countOrders(t *testing.T, failure error, want int64) {
	t.Helper()
	db := sql.OpenDB(&countProbe{ctx: t.Context(), err: failure})
	defer db.Close()
	q := database.Query{}.Where("tenant", "=", "secret-input").OrderBy("id", true).Page(1, 4)
	AssertCount(t, db, orderRepository(t), q, want)
}

func TestAssertCount(t *testing.T) {
	countOrders(t, nil, 3)
}

func TestAssertCountFailures(t *testing.T) {
	assertionFailures(t, map[string]func(*testing.T){
		"mismatch": func(t *testing.T) { countOrders(t, nil, 0) },
		"query":    func(t *testing.T) { countOrders(t, errors.New("invalid DSN: secret-input"), 0) },
		"nil": func(t *testing.T) {
			var db *sql.DB
			AssertCount(t, db, orderRepository(t), database.Query{}, 0)
		},
	})
}
