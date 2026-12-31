package modelcache

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
)

// Invalidations records cache keys alongside MySQL or PostgreSQL writes. A table belongs to
// one store namespace. The callback must be idempotent: a crash after deletion
// or concurrent replay can lead to more than one delivery.
type Invalidations struct {
	writer  *sql.DB
	table   string
	dialect database.Dialect
	forget  func(context.Context, string) error
}

var tableName = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,63}$")

// NewInvalidations borrows the primary pool. Use the same database and table
// for the business transaction, immediate delivery and replay workers.
func NewInvalidations(writer *sql.DB, table string, forget func(context.Context, string) error) (*Invalidations, error) {
	return NewInvalidationsFor(database.MySQL, writer, table, forget)
}

// NewInvalidationsFor selects the SQL dialect for the primary pool and outbox.
func NewInvalidationsFor(dialect database.Dialect, writer *sql.DB, table string, forget func(context.Context, string) error) (*Invalidations, error) {
	if writer == nil || !tableName.MatchString(table) || forget == nil {
		return nil, errors.New("modelcache: expected writer, table and deletion callback")
	}
	switch dialect {
	case database.MySQL:
		table = "`" + table + "`"
	case database.PostgreSQL:
		if len(table) > 63 {
			return nil, errors.New("modelcache: PostgreSQL table name exceeds 63 bytes")
		}
		table = `"` + table + `"`
	default:
		return nil, errors.New("modelcache: unsupported outbox dialect")
	}
	return &Invalidations{writer: writer, table: table, dialect: dialect, forget: forget}, nil
}

func (q *Invalidations) param(n int) string {
	if q.dialect == database.PostgreSQL {
		return "$" + strconv.Itoa(n)
	}
	return "?"
}

// Migration creates an outbox. Automatically dropping pending
// invalidations on rollback would invalidate the delivery guarantee.
func (q *Invalidations) Migration(version uint64) database.Migration {
	if q.dialect == database.PostgreSQL {
		return database.Migration{Version: version, Up: "CREATE TABLE " + q.table + ` (
        event_id VARCHAR(64) PRIMARY KEY,
        cache_key BYTEA NOT NULL,
        attempts BIGINT NOT NULL DEFAULT 0,
        retry_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
        UNIQUE (retry_at, event_id)
    )`}
	}
	return database.Migration{Version: version, Up: "CREATE TABLE " + q.table + ` (
        event_id VARBINARY(64) PRIMARY KEY,
        cache_key VARBINARY(512) NOT NULL,
        attempts BIGINT UNSIGNED NOT NULL DEFAULT 0,
        retry_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
        INDEX retry_order (retry_at, event_id)
    ) ENGINE=InnoDB`}
}

// CacheKeyIndexMigration adds the non-unique lookup index for WithInvalidations.
// Append it after Migration, using a new version so existing histories stay valid.
// Pass the outbox's actual schema on PostgreSQL and an empty string on MySQL.
// Schedule this change for a maintenance window. PostgreSQL transactional
// CREATE INDEX blocks writes, and a failed MySQL DDL may leave dirty history.
func (q *Invalidations) CacheKeyIndexMigration(version uint64, schema string) (database.Migration, error) {
	if q.dialect == database.PostgreSQL {
		if !tableName.MatchString(schema) || len(schema) > 63 {
			return database.Migration{}, errors.New("modelcache: expected an explicit PostgreSQL schema identifier of up to 63 bytes")
		}
		// Index names share a schema namespace. Hash the complete quoted name
		// so tables with long common prefixes still get distinct short names.
		sum := sha256.Sum256([]byte(q.table))
		name := fmt.Sprintf(`"hf_cache_key_%x"`, sum[:16])
		prefix := `"` + schema + `".`
		return database.Migration{
			Version: version,
			Up:      "CREATE INDEX " + name + " ON " + prefix + q.table + " (cache_key)",
			Down:    "DROP INDEX " + prefix + name,
		}, nil
	}
	if schema != "" {
		return database.Migration{}, errors.New("modelcache: expected an empty schema for MySQL")
	}
	return database.Migration{
		Version: version,
		Up:      "CREATE INDEX hf_cache_key ON " + q.table + " (cache_key)",
		Down:    "DROP INDEX hf_cache_key ON " + q.table,
	}, nil
}

func (q *Invalidations) hasPending(ctx context.Context, key string) (bool, error) {
	if key == "" || len(key) > 512 {
		return false, errors.New("modelcache: expected 1-512 byte key")
	}
	var found bool
	err := q.writer.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM "+q.table+" WHERE cache_key="+q.param(1)+")", []byte(key)).Scan(&found)
	return found, err
}

type pending struct{ id, key string }

// Enqueue must be called inside the mutation's Scope. Propagate errors to
// abort that transaction. Cache deletion is attempted only after commit.
func (q *Invalidations) Enqueue(ctx context.Context, tx *transaction.Scope, key string) error {
	if tx == nil || key == "" || len(key) > 512 {
		return errors.New("modelcache: expected transaction and 1-512 byte key")
	}
	p := pending{rand.Text(), key}
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+q.table+" (event_id,cache_key) VALUES ("+q.param(1)+","+q.param(2)+")", p.id, []byte(key)); err != nil {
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
		_, mark := q.writer.ExecContext(ctx, "UPDATE "+q.table+" SET attempts=attempts+1, retry_at=CURRENT_TIMESTAMP(6) WHERE event_id="+q.param(1), p.id)
		return 0, errors.Join(err, mark)
	}
	r, err := q.writer.ExecContext(ctx, "DELETE FROM "+q.table+" WHERE event_id="+q.param(1), p.id)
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
	rows, err := q.writer.QueryContext(ctx, "SELECT event_id,cache_key FROM "+q.table+" ORDER BY retry_at,event_id LIMIT "+q.param(1), limit)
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
