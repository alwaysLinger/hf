package database

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"github.com/hyperf/hf/database/transaction"
)

// PoolOptions sets explicit database/sql limits. Zero lifetimes disable expiry.
type PoolOptions struct {
	MaxOpen, MaxIdle      int
	Lifetime, IdleTimeout time.Duration
}

// ConfigurePool validates all bounds before changing the caller-owned pool.
func ConfigurePool(db *sql.DB, o PoolOptions) error {
	if db == nil || o.MaxOpen < 1 || o.MaxIdle < 0 || o.MaxIdle > o.MaxOpen || o.Lifetime < 0 || o.IdleTimeout < 0 {
		return errors.New("database: invalid pool or limits")
	}
	db.SetMaxOpenConns(o.MaxOpen)
	db.SetMaxIdleConns(o.MaxIdle)
	db.SetConnMaxLifetime(o.Lifetime)
	db.SetConnMaxIdleTime(o.IdleTimeout)
	return nil
}

// Router borrows one writer and optional independent read pools. It does
// not replay failed statements. The caller owns connection health and Close.
type Router struct {
	writer  *sql.DB
	readers []*sql.DB
	next    atomic.Uint64
}

func NewRouter(writer *sql.DB, readers ...*sql.DB) (*Router, error) {
	if writer == nil || slices.Contains(readers, nil) {
		return nil, errors.New("database: missing pool")
	}
	return &Router{writer: writer, readers: slices.Clone(readers)}, nil
}

// Session is a single-goroutine unit of work. Never retain an executor
// returned by Reader or Primary beyond the current operation.
type Session struct {
	router   *Router
	reader   *sql.DB
	tx       *transaction.Scope
	sticky   bool
	position *MySQLPosition
}

// Session chooses one reader for the entire request, round-robin across requests.
func (r *Router) Session() *Session {
	reader := r.writer
	if n := len(r.readers); n != 0 {
		reader = r.readers[(r.next.Add(1)-1)%uint64(n)]
	}
	return &Session{router: r, reader: reader}
}

// Primary returns the active transaction, or the writer for fresh reads.
func (s *Session) Primary() Executor {
	if s.tx != nil {
		return s.tx
	}
	return s.executor(s.router.writer)
}

func (s *Session) executor(target *sql.DB) Executor {
	if s.position != nil {
		return positionedExecutor{s.position, target}
	}
	return target
}

// Reader chooses the active transaction, the writer after a commit (including
// an unknown outcome), or the request's reader. Use Within for mutations.
func (s *Session) Reader() Executor {
	if s.sticky || s.tx != nil {
		return s.Primary()
	}
	return s.executor(s.reader)
}

// BypassCache also stays true while after-commit observers execute.
func (s *Session) BypassCache() bool { return s.position != nil || s.sticky || s.tx != nil }

// Within establishes a transaction on the writer. Use tx.Nested explicitly
// for savepoints. The caller must not use a single session concurrently.
func (s *Session) Within(ctx context.Context, fn func(*transaction.Scope) error) transaction.Outcome {
	if s.tx != nil || fn == nil {
		return transaction.Outcome{State: transaction.NotStarted, Err: errors.New("database: missing callback or nested Within")}
	}
	old := s.sticky
	s.sticky = true
	result := transaction.Within(ctx, s.router.writer, func(tx *transaction.Scope) error {
		// Check on the transaction's own connection before handing control
		// to the callback. A rejected position rolls back without running it.
		if s.position != nil {
			if err := s.position.checkWriter(ctx, tx); err != nil {
				return err
			}
		}
		s.tx = tx
		defer func() { s.tx = nil }()
		return fn(tx)
	})
	if result.State == transaction.RolledBack || result.State == transaction.NotStarted {
		s.sticky = old
	}
	return result
}
