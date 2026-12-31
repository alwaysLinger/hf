package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/hyperf/hf/database/transaction"
)

// The fake counts application statements separately from GTID probes.
// The private MySQL pair in TestLiveReplica checks the actual SQL and roles.
type positionProbe struct {
	valid         bool
	err           error
	reads, writes int
}

func (p *positionProbe) Driver() driver.Driver                        { return nil }
func (p *positionProbe) Connect(context.Context) (driver.Conn, error) { return p, nil }
func (p *positionProbe) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (p *positionProbe) Close() error              { return nil }
func (p *positionProbe) Begin() (driver.Tx, error) { return p, nil }
func (p *positionProbe) Commit() error             { return nil }
func (p *positionProbe) Rollback() error           { return nil }
func (p *positionProbe) QueryContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(q, "GTID_SUBSET") {
		if p.err != nil {
			return nil, p.err
		}
		return &positionRow{p.valid}, nil
	}
	p.reads++
	return &positionRow{true}, nil
}
func (p *positionProbe) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	p.writes++
	return driver.RowsAffected(1), nil
}

type positionRow struct{ value driver.Value }

func (*positionRow) Columns() []string { return []string{"value"} }
func (*positionRow) Close() error      { return nil }
func (r *positionRow) Next(dst []driver.Value) error {
	if r.value == nil {
		return io.EOF
	}
	dst[0], r.value = r.value, nil
	return nil
}

func TestM37PositionGuard(t *testing.T) {
	writer, reader := &positionProbe{valid: true}, &positionProbe{valid: true}
	w, r := sql.OpenDB(writer), sql.OpenDB(reader)
	defer w.Close()
	defer r.Close()
	router, err := NewRouter(w, r)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	pos := MySQLPosition{router, "source", "set"}
	s, err := router.SessionAfterMySQL(ctx, pos)
	if err != nil {
		t.Fatal(err)
	}
	var hit bool
	if err := s.Reader().QueryRowContext(ctx, "read").Scan(&hit); err != nil || !hit || reader.reads != 1 {
		t.Fatal("initial positioned read", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.Reader().QueryRowContext(canceled, "canceled").Scan(&hit); !errors.Is(err, context.Canceled) {
		t.Fatal("lost cancellation", err)
	}
	reader.valid = false
	if rows, err := s.Reader().QueryContext(ctx, "stale"); err == nil {
		rows.Close()
		t.Error("lost replica position accepted")
	}
	reader.valid = true
	probeErr := errors.New("probe unavailable")
	reader.err = probeErr
	if rows, err := s.Reader().QueryContext(ctx, "unknown"); !errors.Is(err, probeErr) {
		if rows != nil {
			rows.Close()
		}
		t.Fatal("lost replica probe error", err)
	}
	reader.err = nil
	writer.err = probeErr
	row := s.Reader().QueryRowContext(ctx, "unknown")
	if err := row.Scan(&hit); !errors.Is(row.Err(), probeErr) || !errors.Is(err, probeErr) {
		t.Error("lost writer probe error", row.Err())
	}
	writer.err = nil
	writer.valid = false
	if _, err := s.Primary().ExecContext(ctx, "write"); err == nil {
		t.Error("demoted writer accepted")
	}
	calls := 0
	out := s.Within(ctx, func(*transaction.Scope) error { calls++; return nil })
	if calls != 0 || out.Err == nil || out.State != transaction.RolledBack {
		t.Errorf("demoted transaction calls=%d outcome=%v", calls, out)
	}
	if writer.reads != 0 || reader.reads != 1 || writer.writes != 0 || w.Stats().InUse != 0 || r.Stats().InUse != 0 {
		t.Fatalf("unexpected execution or leaked connection: writer=%+v reader=%+v in use=%d/%d", writer, reader, w.Stats().InUse, r.Stats().InUse)
	}
}
