package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
)

// MySQLPosition is a process-local lower bound on visible committed GTIDs.
// It is valid only for its originating Router. All pools must point to stable
// individual servers in one unfiltered topology, with GTID mode enabled.
type MySQLPosition struct {
	router   *Router
	source   string
	executed string
}

// MySQLPosition samples the writer after a confirmed commit. Concurrent
// commits may be included, which can conservatively increase fallback reads.
func (r *Router) MySQLPosition(ctx context.Context) (MySQLPosition, error) {
	var mode, source, set string
	var readOnly bool
	const query = "SELECT @@GLOBAL.gtid_mode, @@GLOBAL.server_uuid, @@GLOBAL.gtid_executed, @@GLOBAL.read_only"
	if err := r.writer.QueryRowContext(ctx, query).Scan(&mode, &source, &set, &readOnly); err != nil {
		return MySQLPosition{}, err
	}
	if readOnly || mode != "ON" || source == "" || set == "" {
		return MySQLPosition{}, errors.New("database: expected a writable MySQL source with a non-empty GTID set")
	}
	return MySQLPosition{r, source, set}, nil
}

// SessionAfterMySQL checks the writer, then one reader. If the reader has not applied the
// entire position, use the writer for this session. No lag wait or SQL replay.
// A probe error is returned to the caller. A shared cache cannot prove freshness.
func (r *Router) SessionAfterMySQL(ctx context.Context, pos MySQLPosition) (*Session, error) {
	if pos.router != r || pos.source == "" || pos.executed == "" {
		return nil, errors.New("database: invalid or foreign MySQL position")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := pos.checkWriter(ctx, r.writer); err != nil {
		return nil, err
	}
	s := r.Session()
	s.position = &pos
	if s.reader != r.writer {
		applied, err := pos.applied(ctx, s.reader)
		if err != nil {
			return nil, err
		}
		s.sticky = !applied
	}
	return s, nil
}

// A demoted writer can still contain every old GTID. Check its role and
// identity on each operation, including primary-only and fallback sessions.
func (pos MySQLPosition) checkWriter(ctx context.Context, writer Executor) error {
	const check = "SELECT @@GLOBAL.read_only = 0 AND @@GLOBAL.gtid_mode = 'ON' " +
		"AND @@GLOBAL.server_uuid = ? AND GTID_SUBSET(?, @@GLOBAL.gtid_executed)"
	var valid bool
	if err := writer.QueryRowContext(ctx, check, pos.source, pos.executed).Scan(&valid); err != nil {
		return err
	}
	if !valid {
		return errors.New("database: MySQL writer no longer satisfies the position")
	}
	return nil
}

func (pos MySQLPosition) applied(ctx context.Context, reader *sql.DB) (bool, error) {
	var applied bool
	err := reader.QueryRowContext(ctx, "SELECT @@GLOBAL.gtid_mode = 'ON' AND GTID_SUBSET(?, @@GLOBAL.gtid_executed)", pos.executed).Scan(&applied)
	return applied, err
}

// Recheck before sending SQL, never replay it or silently switch targets.
// Probes cannot make a topology change atomic with the following statement.
// Operators must still fence the old writer before promoting its replacement.
type positionedExecutor struct {
	pos    *MySQLPosition
	target *sql.DB
}

func (db positionedExecutor) check(ctx context.Context) error {
	writer := db.pos.router.writer
	if err := db.pos.checkWriter(ctx, writer); err != nil {
		return err
	}
	if db.target != writer {
		applied, err := db.pos.applied(ctx, db.target)
		if err != nil {
			return err
		}
		if !applied {
			return errors.New("database: MySQL replica no longer satisfies the position")
		}
	}
	return nil
}

func (db positionedExecutor) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	if err := db.check(ctx); err != nil {
		return nil, err
	}
	return db.target.ExecContext(ctx, q, args...)
}

func (db positionedExecutor) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	if err := db.check(ctx); err != nil {
		return nil, err
	}
	return db.target.QueryContext(ctx, q, args...)
}

func (db positionedExecutor) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	if err := db.check(ctx); err != nil {
		// sql.Row has no public error constructor. A connector that can
		// only fail preserves the probe error in both Err and Scan without
		// sending a statement or checking out a real connection.
		failed := sql.OpenDB(probeFailure{err})
		defer failed.Close()
		return failed.QueryRowContext(context.Background(), "")
	}
	return db.target.QueryRowContext(ctx, q, args...)
}

type probeFailure struct{ err error }

func (p probeFailure) Connect(context.Context) (driver.Conn, error) { return nil, p.err }
func (probeFailure) Driver() driver.Driver                          { return nil }
