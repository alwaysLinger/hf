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
	executed string
}

// MySQLPosition samples the writer after a confirmed commit. Concurrent
// commits may be included, which can conservatively increase fallback reads.
func (r *Router) MySQLPosition(ctx context.Context) (MySQLPosition, error) {
	var mode, set string
	if err := r.writer.QueryRowContext(ctx, "SELECT @@GLOBAL.gtid_mode, @@GLOBAL.gtid_executed").Scan(&mode, &set); err != nil {
		return MySQLPosition{}, err
	}
	if mode != "ON" || set == "" {
		return MySQLPosition{}, errors.New("database: expected an enabled, non-empty MySQL GTID set")
	}
	return MySQLPosition{r, set}, nil
}

// SessionAfterMySQL checks one reader once. If the reader has not applied the
// entire position, use the writer for this session. No lag wait or SQL replay.
// A probe error is returned to the caller. A shared cache cannot prove freshness.
func (r *Router) SessionAfterMySQL(ctx context.Context, pos MySQLPosition) (*Session, error) {
	if pos.router != r || pos.executed == "" {
		return nil, errors.New("database: invalid or foreign MySQL position")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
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
