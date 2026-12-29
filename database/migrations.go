package database

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrDirty         = errors.New("database: unfinished migration, inspect the schema and history")
	ErrDrift         = errors.New("database: applied migrations differ from plan")
	ErrIrreversible  = errors.New("database: no rollback statement")
	ErrMigrationBusy = errors.New("database: migration lock unavailable")
)

// Migration contains trusted SQL from the application, one statement per
// direction. An empty Down deliberately makes this migration irreversible.
type Migration struct {
	Version  uint64
	Up, Down string
}

func (m Migration) checksum() []byte {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s%s", len(m.Up), m.Up, m.Down)))
	return sum[:]
}

func validatePlan(history string, plan []Migration) error {
	if !identifier.MatchString(history) {
		return errors.New("database: invalid history table")
	}
	var last uint64
	for _, m := range plan {
		if m.Version <= last || strings.TrimSpace(m.Up) == "" {
			return errors.New("database: each migration needs a positive increasing version and an up statement")
		}
		last = m.Version
	}
	return nil
}

// Migrate applies the missing suffix of a complete, ordered migration plan.
// MySQL DDL can implicitly commit. A persistent marker precedes each operation.
func (d *Database) Migrate(ctx context.Context, history string, plan []Migration) error {
	return d.run(ctx, history, plan, false)
}

// Rollback reverses only the most recently applied version, after checking the
// entire recorded prefix. An empty history is a no-op.
func (d *Database) Rollback(ctx context.Context, history string, plan []Migration) error {
	return d.run(ctx, history, plan, true)
}

func (d *Database) run(ctx context.Context, history string, plan []Migration, down bool) (err error) {
	if err = validatePlan(history, plan); err != nil {
		return err
	}
	c, err := d.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	// GET_LOCK is session scoped. Pin the connection and never return it to
	// the pool on ambiguous lock acquisition or failed release.
	sum := sha256.Sum256([]byte(strings.ToLower(history)))
	lock := fmt.Sprintf("hf:%x", sum[:30])
	var ok, autocommit int
	if err = c.QueryRowContext(ctx, "SELECT GET_LOCK(?, 5), @@autocommit", lock).Scan(&ok, &autocommit); err != nil {
		discard(c)
		return err
	}
	if ok != 1 {
		return ErrMigrationBusy
	}
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		var released int
		if e := c.QueryRowContext(release, "SELECT RELEASE_LOCK(?)", lock).Scan(&released); e != nil || released != 1 {
			discard(c)
			err = errors.Join(err, errors.New("database: could not confirm lock release"), e)
		}
	}()
	if autocommit != 1 {
		return errors.New("database: migration requires autocommit")
	}
	table := quote(history)
	if _, err = c.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS "+table+" (version BIGINT UNSIGNED PRIMARY KEY, digest BINARY(32) NOT NULL, state VARCHAR(8) NOT NULL) ENGINE=InnoDB"); err != nil {
		return err
	}
	n, err := prefix(ctx, c, table, plan)
	if err != nil {
		return err
	}
	if down {
		if n == 0 {
			return nil
		}
		m := plan[n-1]
		if strings.TrimSpace(m.Down) == "" {
			return ErrIrreversible
		}
		if err = mark(ctx, c, "UPDATE "+table+" SET state = 'down' WHERE version = ? AND state = 'applied'", m.Version); err != nil {
			return err
		}
		if _, err = c.ExecContext(ctx, m.Down); err != nil {
			return fmt.Errorf("migration %d down: %w", m.Version, errors.Join(ErrDirty, err))
		}
		return finish(ctx, c, "DELETE FROM "+table+" WHERE version = ? AND state = 'down'", m.Version)
	}
	for _, m := range plan[n:] {
		if err = mark(ctx, c, "INSERT INTO "+table+" (version,digest,state) VALUES (?,?,'up')", m.Version, m.checksum()); err != nil {
			return err
		}
		if _, err = c.ExecContext(ctx, m.Up); err != nil {
			return fmt.Errorf("migration %d up: %w", m.Version, errors.Join(ErrDirty, err))
		}
		if err = finish(ctx, c, "UPDATE "+table+" SET state = 'applied' WHERE version = ? AND state = 'up'", m.Version); err != nil {
			return err
		}
	}
	return nil
}

func discard(c *sql.Conn) {
	_ = c.Raw(func(any) error { return driver.ErrBadConn })
}

func mark(ctx context.Context, c *sql.Conn, query string, args ...any) error {
	n, err := affected(c.ExecContext(ctx, query, args...))
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrDrift
	}
	return nil
}

func finish(ctx context.Context, c *sql.Conn, query string, version uint64) error {
	if err := mark(ctx, c, query, version); err != nil {
		return fmt.Errorf("migration %d final state unconfirmed: %w", version, err)
	}
	return nil
}

func checkVersion(plan []Migration, i int, v uint64, digest []byte, state string) error {
	if state != "applied" {
		return fmt.Errorf("migration %d (%s): %w", v, state, ErrDirty)
	}
	if i >= len(plan) || plan[i].Version != v || !bytes.Equal(plan[i].checksum(), digest) {
		return fmt.Errorf("migration %d: %w", v, ErrDrift)
	}
	return nil
}

func prefix(ctx context.Context, c *sql.Conn, table string, plan []Migration) (int, error) {
	rows, err := c.QueryContext(ctx, "SELECT version,digest,state FROM "+table+" ORDER BY version")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var version uint64
		var digest []byte
		var state string
		if err = rows.Scan(&version, &digest, &state); err != nil {
			return 0, err
		}
		if err = checkVersion(plan, n, version, digest, state); err != nil {
			return 0, err
		}
		n++
	}
	return n, rows.Err()
}
