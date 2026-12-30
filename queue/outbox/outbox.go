// Package outbox provides a same-database, single-logical-subscriber job
// journal. Receipt and user SQL commit together. It cannot deduplicate external
// effects such as payments or calls to another service.
package outbox

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/hyperf/hf/queue"
)

// Schema is the MySQL DDL. Apply through a migration before accepting work.
//
//go:embed schema.sql
var Schema string

type Executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// Enqueue must be called in the business transaction, before it commits.
func Enqueue(ctx context.Context, tx Executor, m queue.Message) error {
	return EnqueueAfter(ctx, tx, m, 0)
}

// EnqueueAfter schedules the first claim against the database clock.
// The delay starts at insertion, and the job stays invisible until commit.
func EnqueueAfter(ctx context.Context, tx Executor, m queue.Message, delay time.Duration) error {
	if tx == nil || delay < 0 || delay%time.Microsecond != 0 {
		return errors.New("outbox: executor and nonnegative whole-microsecond delay required")
	}
	if m.Generation != 0 {
		return ErrMismatch
	}
	b, e := queue.Encode(m)
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, "INSERT INTO hf_jobs(job_id,envelope,next_at) VALUES(?,?,TIMESTAMPADD(MICROSECOND,?,NOW(6)))", m.ID, b, delay.Microseconds())
	return e
}

type Store struct{ DB *sql.DB }
type Config struct {
	// Recheck even a successfully published message if it still lacks a receipt.
	ReceiptWait     time.Duration
	Batch, MaxSends int
}

var ErrMismatch = errors.New("outbox: envelope mismatch")
var ErrNotReplayable = errors.New("outbox: expected a dead or exhausted job")

// ErrReplayConflict means the requested generation cannot be replayed.
// The job may be missing, no longer parked or unable to advance further.
var ErrReplayConflict = fmt.Errorf("%w at the requested generation", ErrNotReplayable)

// Relay claims due jobs with a compare-and-set. A crashed publisher leaves a
// deadline, never a permanent lock. A transport timeout is an unknown outcome.
func (s Store) Relay(ctx context.Context, p queue.Publisher, c Config) (int, error) {
	if s.DB == nil || p == nil || c.Batch < 1 || c.Batch > 1000 || c.MaxSends < 1 || c.MaxSends > 100000 || c.ReceiptWait < time.Millisecond {
		return 0, errors.New("outbox: need db, publisher, batch 1..1000, sends 1..100000 and positive receipt wait")
	}
	rows, e := s.DB.QueryContext(ctx, "SELECT job_id,envelope,sends,generation FROM hf_jobs WHERE state='pending' AND next_at<=NOW(6) ORDER BY next_at,job_id LIMIT ?", c.Batch)
	if e != nil {
		return 0, e
	}
	type candidate struct {
		id         string
		b          []byte
		sends      int
		generation uint64
	}
	var list []candidate
	for rows.Next() {
		var v candidate
		if e = rows.Scan(&v.id, &v.b, &v.sends, &v.generation); e != nil {
			rows.Close()
			return 0, e
		}
		list = append(list, v)
	}
	if e = rows.Err(); e != nil {
		return 0, e
	}
	if e = rows.Close(); e != nil {
		return 0, e
	}
	var issues error
	sent := 0
	for _, v := range list {
		if ctx.Err() != nil {
			return sent, errors.Join(issues, ctx.Err())
		}
		const claim = " WHERE job_id=? AND state='pending' AND sends=? AND generation=? AND next_at<=NOW(6)"
		if v.sends >= c.MaxSends {
			_, e = s.DB.ExecContext(ctx, "UPDATE hf_jobs SET state='exhausted'"+claim, v.id, v.sends, v.generation)
			if e != nil {
				return sent, errors.Join(issues, e)
			}
			continue
		}
		result, e := s.DB.ExecContext(ctx, "UPDATE hf_jobs SET sends=sends+1,next_at=TIMESTAMPADD(MICROSECOND,?,NOW(6))"+claim, c.ReceiptWait.Microseconds(), v.id, v.sends, v.generation)
		if e != nil {
			return sent, errors.Join(issues, e)
		}
		n, e := result.RowsAffected()
		if e != nil {
			return sent, errors.Join(issues, e)
		}
		if n == 0 {
			continue
		}
		m, e := queue.Decode(v.b)
		if e != nil || m.ID != v.id {
			issues = errors.Join(issues, ErrMismatch)
			continue
		}
		m.Generation = v.generation
		if e = p.Publish(ctx, m); e != nil {
			issues = errors.Join(issues, e)
			continue
		}
		sent++
	}
	return sent, issues
}

// Handler is called within a local SQL transaction. Do not commit it yourself.
type Handler func(context.Context, *sql.Tx, queue.Message) error

func (s Store) finish(ctx context.Context, m queue.Message, fn Handler, attempts int) error {
	if s.DB == nil {
		return errors.New("outbox: missing db")
	}
	original := m
	original.Generation = 0
	body, e := queue.Encode(original)
	if e != nil {
		return e
	}
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var state string
	var saved []byte
	var generation uint64
	var sends int
	if e = tx.QueryRowContext(ctx, "SELECT state,envelope,generation,sends FROM hf_jobs WHERE job_id=? FOR UPDATE", m.ID).Scan(&state, &saved, &generation, &sends); e != nil {
		return e
	}
	if !bytes.Equal(saved, body) || m.Generation > generation {
		return ErrMismatch
	}
	// A delivery from a previous generation can no longer change a replayed job.
	if m.Generation < generation {
		return tx.Commit()
	}
	if sends == 0 {
		return ErrMismatch
	}
	// Exhaustion only stops automatic sends. A delayed real delivery can finish.
	switch state {
	case "done", "dead":
		return tx.Commit()
	case "pending", "exhausted":
	default:
		return errors.New("outbox: unknown state")
	}
	state = "dead"
	if fn != nil {
		if e = fn(ctx, tx, m); e != nil {
			return e
		}
		state = "done"
	}
	if _, e = tx.ExecContext(ctx, "UPDATE hf_jobs SET state=?,failed_attempts=? WHERE job_id=?", state, attempts, m.ID); e != nil {
		return e
	}
	return tx.Commit()
}

func (s Store) Wrap(fn Handler) queue.Handler {
	return func(ctx context.Context, m queue.Message) error {
		if fn == nil {
			return errors.New("outbox: nil handler")
		}
		return s.finish(ctx, m, fn, 0)
	}
}

// DeadLetter durably parks a failed job. Missing or tampered messages cannot
// poison a legitimate job with the same ID. Do not log payloads or credentials.
func (s Store) DeadLetter(ctx context.Context, f queue.Failure) error {
	return s.finish(ctx, f.Message, nil, f.Attempts)
}

// Replay resets any currently dead or exhausted job by ID. Use ReplayAt
// when approval is tied to a particular generation.
func (s Store) Replay(ctx context.Context, id string) error {
	return s.replay(ctx, id, nil)
}

// ReplayAt atomically resets a dead or exhausted job only at the observed
// generation. On ErrReplayConflict inspect the job again before retrying.
func (s Store) ReplayAt(ctx context.Context, id string, generation uint64) error {
	return s.replay(ctx, id, &generation)
}

func (s Store) replay(ctx context.Context, id string, generation *uint64) error {
	if s.DB == nil {
		return errors.New("outbox: missing db")
	}
	query := "UPDATE hf_jobs SET state='pending',generation=generation+1,sends=0,failed_attempts=0,next_at=NOW(6) WHERE job_id=? AND state IN ('dead','exhausted')"
	args := []any{id}
	conflict := ErrNotReplayable
	if generation != nil {
		query += " AND generation=? AND generation<?"
		args = append(args, *generation, uint64(math.MaxUint64))
		conflict = ErrReplayConflict
	}
	r, e := s.DB.ExecContext(ctx, query, args...)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return conflict
	}
	return nil
}
