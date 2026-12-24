package modelcache

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"regexp"

	"github.com/huangdijia/hyperf-go/src/data"
	"github.com/huangdijia/hyperf-go/src/database"
)

// Invalidations records cache keys alongside MySQL writes. A table belongs to
// one store namespace. The callback must be idempotent: a crash after deletion
// or concurrent replay can lead to more than one delivery.
type Invalidations struct {
	writer *sql.DB
	table  string
	forget func(context.Context, string) error
}

var tableName = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,63}$")

// NewInvalidations borrows the primary pool. Use the same database and table
// for the business transaction, immediate delivery and replay workers.
func NewInvalidations(writer *sql.DB, table string, forget func(context.Context, string) error) (*Invalidations, error) {
	if writer == nil || !tableName.MatchString(table) || forget == nil {
		return nil, errors.New("modelcache: expected writer, table and deletion callback")
	}
	return &Invalidations{writer, "`" + table + "`", forget}, nil
}

// Migration creates an InnoDB outbox. Automatically dropping pending
// invalidations on rollback would invalidate the delivery guarantee.
func (q *Invalidations) Migration(version uint64) database.Migration {
	return database.Migration{Version: version, Up: "CREATE TABLE " + q.table + ` (
        event_id VARBINARY(64) PRIMARY KEY,
        cache_key VARBINARY(512) NOT NULL,
        attempts BIGINT UNSIGNED NOT NULL DEFAULT 0,
        retry_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
        INDEX retry_order (retry_at, event_id)
    ) ENGINE=InnoDB`}
}

type pending struct{ id, key string }

// Enqueue must be called inside the mutation's Scope. Propagate errors to
// abort that transaction. Cache deletion is attempted only after commit.
func (q *Invalidations) Enqueue(ctx context.Context, tx *data.Scope, key string) error {
	if tx == nil || key == "" || len(key) > 512 {
		return errors.New("modelcache: expected transaction and 1-512 byte key")
	}
	p := pending{rand.Text(), key}
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+q.table+" (event_id,cache_key) VALUES (?,?)", p.id, []byte(key)); err != nil {
		return err
	}
	tx.AfterCommit(func(c context.Context) error {
		_, err := q.deliver(c, p)
		return err
	})
	return nil
}

// A faulty callback must not stop replay of independent keys.
func (q *Invalidations) invalidate(ctx context.Context, key string) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("modelcache: invalidation callback panicked")
		}
	}()
	return q.forget(ctx, key)
}

// Never acknowledge by key: another commit may have enqueued the same key
// while the callback was running. No database lock is held across Redis I/O.
func (q *Invalidations) deliver(ctx context.Context, p pending) (int, error) {
	if err := q.invalidate(ctx, p.key); err != nil {
		// Place persistent failures behind newer work. Losing this hint does
		// not remove the pending delivery.
		_, mark := q.writer.ExecContext(ctx, "UPDATE "+q.table+" SET attempts=attempts+1, retry_at=CURRENT_TIMESTAMP(6) WHERE event_id=?", p.id)
		return 0, errors.Join(err, mark)
	}
	r, err := q.writer.ExecContext(ctx, "DELETE FROM "+q.table+" WHERE event_id=?", p.id)
	if err != nil {
		return 0, err
	}
	n, err := r.RowsAffected()
	return int(n), err
}

// Replay processes one bounded batch and counts records acknowledged by
// this worker, continuing past individual failures. Multiple workers may race.
func (q *Invalidations) Replay(ctx context.Context, limit int) (int, error) {
	if limit < 1 || limit > 1000 {
		return 0, errors.New("modelcache: batch size must be 1-1000")
	}
	rows, err := q.writer.QueryContext(ctx, "SELECT event_id,cache_key FROM "+q.table+" ORDER BY retry_at,event_id LIMIT ?", limit)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	batch := make([]pending, 0, limit)
	for rows.Next() {
		var p pending
		if err = rows.Scan(&p.id, &p.key); err != nil {
			return 0, err
		}
		batch = append(batch, p)
	}
	if err = rows.Err(); err != nil {
		return 0, err
	}
	if err = rows.Close(); err != nil {
		return 0, err
	}
	var n int
	var failures []error
	for _, p := range batch {
		if err = ctx.Err(); err != nil {
			return n, errors.Join(append(failures, err)...)
		}
		marked, e := q.deliver(ctx, p)
		n += marked
		if e != nil {
			failures = append(failures, e)
		}
	}
	return n, errors.Join(failures...)
}
