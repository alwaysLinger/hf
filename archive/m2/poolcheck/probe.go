// Package poolcheck exercises database/sql with an in-memory test driver.
package poolcheck

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
)

type source struct {
	reset                                 bool
	opens, closes, resets, bad, successes atomic.Int64
}

func (s *source) Driver() driver.Driver            { return s }
func (s *source) Open(string) (driver.Conn, error) { return s.Connect(context.Background()) }
func (s *source) Connect(ctx context.Context) (driver.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := &session{src: s, id: s.opens.Add(1)}
	if s.reset {
		return resettable{c}, nil
	}
	return c, nil // deliberately lacks driver.SessionResetter
}

type session struct {
	src    *source
	id     int64
	tenant string
	broken bool
}

func (c *session) state() *session           { return c }
func (c *session) Begin() (driver.Tx, error) { return nil, errors.New("unsupported transaction") }
func (c *session) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unsupported statement")
}
func (c *session) Close() error { c.src.closes.Add(1); return nil }
func (c *session) ExecContext(ctx context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if query != "probe" {
		return nil, errors.New("unknown probe")
	}
	if c.broken {
		c.src.bad.Add(1)
		return nil, driver.ErrBadConn // before any business effect
	}
	c.src.successes.Add(1)
	return driver.RowsAffected(1), nil
}

type resettable struct{ *session }

func (c resettable) ResetSession(context.Context) error {
	c.src.resets.Add(1)
	c.tenant = ""
	return nil // a latent disconnect is detected by the next operation
}

type Report struct {
	ResetEnabled    bool   `json:"reset_enabled"`
	WaitCount       int64  `json:"wait_count"`
	WaitCanceled    bool   `json:"wait_canceled"`
	IdleAfterReturn int    `json:"idle_after_return"`
	First           int64  `json:"first_connection"`
	Second          int64  `json:"second_connection"`
	Observed        string `json:"next_tenant_seen"`
	Resets          int64  `json:"resets"`
	BadConnections  int64  `json:"bad_connections"`
	Replacement     int64  `json:"replacement_connection"`
	Effects         int64  `json:"effects"`
	Opened          int64  `json:"opened"`
	Closed          int64  `json:"closed"`
}

// withSession keeps the physical driver connection inside the Raw callback.
func withSession(ctx context.Context, db *sql.DB, fn func(*session) error) error {
	c, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	err = c.Raw(func(v any) error { return fn(v.(interface{ state() *session }).state()) })
	return errors.Join(err, c.Close())
}

func checkWait(ctx context.Context, db *sql.DB) error {
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		c, err := db.Conn(child)
		if err == nil {
			err = errors.Join(errors.New("unexpected second checkout"), c.Close())
		}
		done <- err
	}()
	// Cancel only after database/sql has actually enqueued the waiter.
	for db.Stats().WaitCount == 0 {
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			return ctx.Err()
		default:
			runtime.Gosched()
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		return fmt.Errorf("expected waiter cancellation, got %v", err)
	}
	if db.Stats().InUse != 1 {
		return errors.New("cancellation disturbed the holder")
	}
	return nil
}

// Run creates one isolated standard pool. Supply a context with a deadline.
func Run(ctx context.Context, reset bool) (r Report, err error) {
	r.ResetEnabled = reset
	src := &source{reset: reset}
	db := sql.OpenDB(src)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	defer func() {
		err = errors.Join(err, db.Close())
		r.Opened, r.Closed = src.opens.Load(), src.closes.Load()
		if err == nil && (r.Opened != 2 || r.Closed != r.Opened) {
			err = errors.New("unexpected physical connection counts")
		}
	}()

	err = withSession(ctx, db, func(c *session) error {
		r.First, c.tenant = c.id, "alice"
		return checkWait(ctx, db)
	})
	if err != nil {
		return r, err
	}
	stats := db.Stats()
	r.WaitCanceled, r.WaitCount, r.IdleAfterReturn = true, stats.WaitCount, stats.Idle
	if stats.WaitCount != 1 || stats.Idle != 1 || stats.InUse != 0 {
		return r, errors.New("connection not returned")
	}

	err = withSession(ctx, db, func(c *session) error {
		r.Second, r.Observed = c.id, c.tenant
		c.broken = true
		return nil
	})
	if err != nil {
		return r, err
	}
	r.Resets = src.resets.Load()
	if r.First != r.Second || (reset && (r.Resets != 1 || r.Observed != "")) ||
		(!reset && (r.Resets != 0 || r.Observed != "alice")) {
		return r, errors.New("unexpected session reuse or isolation")
	}
	if _, err = db.ExecContext(ctx, "probe"); err != nil {
		return r, err
	}
	r.BadConnections, r.Effects = src.bad.Load(), src.successes.Load()
	err = withSession(ctx, db, func(c *session) error { r.Replacement = c.id; return nil })
	if err != nil {
		return r, err
	}
	if r.BadConnections != 1 || r.Effects != 1 || r.Replacement == r.First {
		return r, errors.New("bad connection was not replaced exactly once")
	}
	return r, nil
}
