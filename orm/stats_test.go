package orm_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/orm"
)

// Exercise database/sql scan and iteration failures without a live service.
type statsProbe struct {
	calls int
	query func([]driver.NamedValue) (driver.Rows, error)
}

func (*statsProbe) Driver() driver.Driver                          { return nil }
func (p *statsProbe) Connect(context.Context) (driver.Conn, error) { return p, nil }
func (*statsProbe) Close() error                                   { return nil }
func (*statsProbe) Prepare(string) (driver.Stmt, error)            { return nil, errors.New("unexpected prepare") }
func (*statsProbe) Begin() (driver.Tx, error)                      { return nil, errors.New("unexpected transaction") }
func (p *statsProbe) QueryContext(_ context.Context, _ string, args []driver.NamedValue) (driver.Rows, error) {
	p.calls++
	return p.query(args)
}

type statsRows struct {
	fields []string
	row    []driver.Value
	err    error
}

func (r *statsRows) Columns() []string { return r.fields }
func (*statsRows) Close() error        { return nil }
func (r *statsRows) Next(dest []driver.Value) error {
	if r.row == nil {
		return r.err
	}
	copy(dest, r.row)
	r.row = nil
	return nil
}

func TestRelationStatsErrors(t *testing.T) {
	m := trackingModel(t)
	ctx := t.Context()
	keys := []int{1}
	q := database.Query{}
	stop := errors.New("stats interrupted")
	probe := &statsProbe{query: func([]driver.NamedValue) (driver.Rows, error) { return nil, stop }}
	db := sql.OpenDB(probe)
	defer db.Close()

	ids := make([]any, 999)
	for i := range ids {
		ids[i] = i
	}
	for _, bad := range []database.Query{
		q.Page(1, 0), q.OrderBy("id", false), q.Where("missing", "=", 1), q.WhereIn("id", ids...),
	} {
		if got, err := orm.WithCount(ctx, db, m, bad, "parent_id", keys); got != nil || err == nil {
			t.Fatal("accepted invalid filters", got, err)
		}
	}
	if got, err := orm.WithExists(ctx, db, m, q, "missing", keys); got != nil || err == nil {
		t.Fatal("accepted unmapped foreign key", got, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := orm.WithExists(cancelled, db, m, q, "parent_id", keys); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(got, err)
	}
	if probe.calls != 0 {
		t.Fatal("unexpected query", probe.calls)
	}

	// The owner key can differ from the model's primary key type.
	type code string
	probe.query = func(args []driver.NamedValue) (driver.Rows, error) {
		if len(args) != 2 {
			t.Fatalf("expected two distinct keys, got %v", args)
		}
		return &statsRows{[]string{"parent_id"}, []driver.Value{[]byte("alpha")}, io.EOF}, nil
	}
	seen, err := orm.WithExists(ctx, db, m, q, "parent_id", []code{"alpha", "beta", "alpha"})
	if err != nil || len(seen) != 2 || !seen["alpha"] || seen["beta"] {
		t.Fatal("named string key", seen, err)
	}

	countFields := []string{"parent_id", "n"}
	probe.query = func(args []driver.NamedValue) (driver.Rows, error) {
		if len(args) != 999 {
			t.Fatalf("bound %d parameters", len(args))
		}
		return &statsRows{countFields, []driver.Value{int64(1), int64(2)}, stop}, nil
	}
	if got, err := orm.WithCount(ctx, db, m, q.WhereIn("id", ids[:998]...), "parent_id", keys); got != nil || !errors.Is(err, stop) {
		t.Fatal("iteration failure after a valid row", got, err)
	}
	for _, invalid := range []driver.Value{"broken", int64(2)} {
		probe.query = func([]driver.NamedValue) (driver.Rows, error) {
			return &statsRows{countFields, []driver.Value{invalid, int64(2)}, io.EOF}, nil
		}
		if got, err := orm.WithCount(ctx, db, m, q, "parent_id", keys); got != nil || err == nil {
			t.Fatal("accepted invalid or unrelated key", got, err)
		}
	}

	// A later query failure must discard the first 500 results.
	keys = make([]int, 501)
	for i := range keys {
		keys[i] = i + 1
	}
	probe.calls = 0
	probe.query = func([]driver.NamedValue) (driver.Rows, error) {
		if probe.calls == 1 {
			return &statsRows{[]string{"parent_id"}, []driver.Value{int64(1)}, io.EOF}, nil
		}
		return nil, stop
	}
	if got, err := orm.WithExists(ctx, db, m, q, "parent_id", keys); got != nil || !errors.Is(err, stop) || probe.calls != 2 {
		t.Fatal("second batch failure", got, err, probe.calls)
	}
}
