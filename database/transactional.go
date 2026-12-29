package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
)

// MigrateFor uses the MySQL migration protocol or applies the entire missing
// suffix atomically on PostgreSQL and SQLite. Use only trusted application DDL
// and a dedicated history table. Driver and dialect must match.
func (d *Database) MigrateFor(ctx context.Context, dialect Dialect, history string, plan []Migration) error {
	if dialect == MySQL {
		return d.Migrate(ctx, history, plan)
	}
	return d.transactional(ctx, dialect, history, plan, false)
}

// RollbackFor reverts only the last recorded version for the selected dialect.
func (d *Database) RollbackFor(ctx context.Context, dialect Dialect, history string, plan []Migration) error {
	if dialect == MySQL {
		return d.Rollback(ctx, history, plan)
	}
	return d.transactional(ctx, dialect, history, plan, true)
}

// This is a deliberately narrow guard against transaction control, scripts
// and accidental non-DDL, not a parser or a sandbox for untrusted input.
var migrationDDL = regexp.MustCompile(`(?i)^(create\s+(table|(unique\s+)?index)|alter\s+table|drop\s+(table|index))\s+`)

func transactionalPlan(dialect Dialect, history string, plan []Migration) error {
	if dialect != PostgreSQL && dialect != SQLite {
		return fmt.Errorf("database: unsupported migration dialect %q", dialect)
	}
	if err := validatePlan(history, plan); err != nil {
		return err
	}
	if !dialect.valid(history) {
		return errors.New("database: invalid history name for dialect")
	}
	for _, m := range plan {
		if m.Version > math.MaxInt64 {
			return fmt.Errorf("migration %d: version exceeds signed BIGINT", m.Version)
		}
		for _, statement := range []string{m.Up, m.Down} {
			statement = strings.TrimSpace(statement)
			if statement == "" { // Only Down may be omitted.
				continue
			}
			if !migrationDDL.MatchString(statement) || strings.ContainsAny(strings.TrimSuffix(statement, ";"), ";\x00") {
				return fmt.Errorf("migration %d: expected one table or index DDL statement", m.Version)
			}
		}
	}
	return nil
}

func (d *Database) transactional(ctx context.Context, dialect Dialect, history string, plan []Migration, down bool) (err error) {
	if err := transactionalPlan(dialect, history, plan); err != nil {
		return err
	}
	var opts sql.TxOptions
	if dialect == PostgreSQL {
		opts.Isolation = sql.LevelReadCommitted
	}
	tx, err := d.BeginTx(ctx, &opts)
	if err != nil {
		return migrationLockError(dialect, err)
	}
	defer func() {
		if e := tx.Rollback(); e != nil && !errors.Is(e, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("migration rollback unconfirmed: %w", e))
		}
	}()
	table := dialect.quote(history)
	if err = lockHistory(ctx, tx, dialect, table); err != nil {
		return migrationLockError(dialect, err)
	}
	n, err := transactionPrefix(ctx, tx, table, plan)
	if err != nil {
		return err
	}
	if down {
		if n > 0 {
			m := plan[n-1]
			if strings.TrimSpace(m.Down) == "" {
				return ErrIrreversible
			}
			if _, err = tx.ExecContext(ctx, m.Down); err != nil {
				return fmt.Errorf("migration %d down: %w", m.Version, err)
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE version = "+dialect.param(1), int64(m.Version)); err != nil {
				return fmt.Errorf("migration %d remove history: %w", m.Version, err)
			}
			n--
		}
	} else {
		insert := "INSERT INTO " + table + " (version,digest,state) VALUES (" + dialect.params(1, 2) + ",'applied')"
		for _, m := range plan[n:] {
			if _, err = tx.ExecContext(ctx, m.Up); err != nil {
				return fmt.Errorf("migration %d up: %w", m.Version, err)
			}
			if _, err = tx.ExecContext(ctx, insert, int64(m.Version), m.checksum()); err != nil {
				return fmt.Errorf("migration %d add history: %w", m.Version, err)
			}
		}
		n = len(plan)
	}
	// Verify that the expected history is present even if a trigger suppressed a write.
	actual, err := transactionPrefix(ctx, tx, table, plan)
	if err != nil {
		return err
	}
	if actual != n {
		return ErrDrift
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("migration commit unconfirmed: %w", err)
	}
	return nil
}

func lockHistory(ctx context.Context, tx *sql.Tx, dialect Dialect, table string) error {
	digest := "BLOB"
	if dialect == PostgreSQL {
		// Protect first creation too. Transaction-scoped locks release on either exit.
		var acquired bool
		if err := tx.QueryRowContext(ctx,
			"SELECT pg_catalog.pg_try_advisory_xact_lock(pg_catalog.hashtextextended($1, 0))",
			"hf:migration:"+table).Scan(&acquired); err != nil {
			return err
		}
		if !acquired {
			return ErrMigrationBusy
		}
		digest = "BYTEA"
	}
	if _, err := tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS "+table+
		" (version BIGINT NOT NULL PRIMARY KEY, digest "+digest+" NOT NULL, state VARCHAR(8) NOT NULL)"); err != nil {
		return err
	}
	if dialect == SQLite {
		// On existing tables a deferred SQLite transaction still needs to
		// claim the database writer before reading the version prefix.
		_, err := tx.ExecContext(ctx, "UPDATE "+table+" SET state = state WHERE 1 = 0")
		return err
	}
	return nil
}

// Keep the optional SQLite driver out of the framework module. Preserve the
// original driver error for callers that inspect numeric SQLite result codes.
func migrationLockError(dialect Dialect, err error) error {
	if dialect == SQLite {
		switch err.Error() {
		case "database is locked", "database table is locked", "database schema is locked":
			return errors.Join(ErrMigrationBusy, err)
		}
	}
	return err
}

func transactionPrefix(ctx context.Context, tx *sql.Tx, table string, plan []Migration) (int, error) {
	rows, err := tx.QueryContext(ctx, "SELECT version,digest,state FROM "+table+" ORDER BY version")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var version int64
		var state string
		var digest []byte
		if err := rows.Scan(&version, &digest, &state); err != nil {
			return 0, err
		}
		if err := checkVersion(plan, n, uint64(version), digest, state); err != nil {
			return 0, err
		}
		n++
	}
	return n, rows.Err()
}
