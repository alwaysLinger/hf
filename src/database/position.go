package database

import (
	"context"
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
	// A demoted writer can still contain every old GTID. Verify its role
	// and identity even when there are no readers or a reader has caught up.
	const check = "SELECT @@GLOBAL.read_only = 0 AND @@GLOBAL.gtid_mode = 'ON' " +
		"AND @@GLOBAL.server_uuid = ? AND GTID_SUBSET(?, @@GLOBAL.gtid_executed)"
	var valid bool
	if err := r.writer.QueryRowContext(ctx, check, pos.source, pos.executed).Scan(&valid); err != nil {
		return nil, err
	}
	if !valid {
		return nil, errors.New("database: MySQL writer no longer satisfies the position")
	}
	s := r.Session()
	s.positioned = true
	if s.reader == r.writer {
		return s, nil
	}
	var applied bool
	err := s.reader.QueryRowContext(ctx, "SELECT @@GLOBAL.gtid_mode = 'ON' AND GTID_SUBSET(?, @@GLOBAL.gtid_executed)", pos.executed).Scan(&applied)
	if err != nil {
		return nil, err
	}
	s.sticky = !applied
	return s, nil
}
