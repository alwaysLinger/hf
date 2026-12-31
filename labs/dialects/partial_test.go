package dialects

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/orm"
)

func TestPartialSQLite(t *testing.T) {
	exercisePartial(t, database.SQLite, "sqlite3", filepath.Join(t.TempDir(), "partial.db"))
}

func TestPartialPostgreSQL(t *testing.T) {
	if os.Getenv("M9_PG") != "1" {
		t.Skip("requires local PostgreSQL")
	}
	exercisePartial(t, database.PostgreSQL, "postgres", "host=127.0.0.1 port=15432 dbname=postgres user=labadmin sslmode=disable connect_timeout=4")
}

func exercisePartial(t *testing.T, d database.Dialect, driver, dsn string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	pool, err := sql.Open(driver, dsn)
	check(t, err)
	defer pool.Close()
	pool.SetMaxOpenConns(2)
	db, err := database.New(pool)
	check(t, err)
	suffix := fmt.Sprint(time.Now().UnixNano())
	table, history := "hf_partial"+suffix, "hf_partial_log"+suffix
	plan := []database.Migration{{
		Version: 1,
		Up:      "CREATE TABLE " + table + " (id BIGINT PRIMARY KEY, team_id BIGINT NOT NULL, units BIGINT NOT NULL, deleted_at BIGINT NULL)",
		Down:    "DROP TABLE " + table,
	}}
	check(t, db.MigrateFor(ctx, d, history, plan))
	defer func() {
		clean, stop := context.WithTimeout(context.Background(), 4*time.Second)
		defer stop()
		for _, name := range []string{table, history} {
			if _, err := db.ExecContext(clean, "DROP TABLE IF EXISTS "+name); err != nil {
				t.Error(err)
			}
		}
	}()

	repo, err := database.NewRepositoryFor(d, database.Model[item]{
		Table: table, Key: "id", Columns: []string{"team_id", "units", "deleted_at"},
		Values: func(v item) []any { return []any{v.TeamID, v.Units, v.Deleted} },
		Dest:   func(v *item) []any { return []any{&v.ID, &v.TeamID, &v.Units, &v.Deleted} },
	})
	check(t, err)
	var updates []item
	model, err := orm.New(repo, orm.Options[item, int64]{
		Key: func(v item) int64 { return v.ID }, DeletedAt: "deleted_at",
		Deleted: func(v item) bool { return v.Deleted.Valid },
		Mark: func(v *item, at *time.Time) {
			v.Deleted = sql.NullInt64{}
			if at != nil {
				v.Deleted = sql.NullInt64{Int64: at.Unix(), Valid: true}
			}
		},
		AfterCommit: func(_ context.Context, e orm.Event, v item) error {
			if e == orm.Updated {
				updates = append(updates, v)
			}
			return nil
		},
	})
	check(t, err)
	commit := func(fn func(*transaction.Scope) error) {
		t.Helper()
		if out := db.Within(ctx, fn); out.State != transaction.Committed || out.Err != nil {
			t.Fatal(out)
		}
	}
	commit(func(tx *transaction.Scope) error { return model.Create(ctx, tx, item{ID: 1, TeamID: 7, Units: 5}) })

	// Pin the other writer so the snapshot and dirty write run on a different
	// connection. The peer commits between those operations, even on SQLite.
	peer, err := pool.Conn(ctx)
	check(t, err)
	defer peer.Close()
	before, err := model.Find(ctx, db, 1)
	check(t, err)
	edited := before
	edited.Units = 0
	fields, err := model.Dirty(before, edited)
	if err != nil || !slices.Equal(fields, []string{"units"}) {
		t.Fatal(fields, err)
	}
	_, err = peer.ExecContext(ctx, "UPDATE "+table+" SET team_id=84 WHERE id=1")
	check(t, err)
	commit(func(tx *transaction.Scope) error { return model.UpdateDirty(ctx, tx, before, edited) })
	want := item{ID: 1, TeamID: 84, Units: 0}
	merged, err := model.Find(ctx, db, 1)
	if err != nil || merged != want || !slices.Equal(updates, []item{want}) {
		t.Fatal("merged row", merged, updates, err)
	}
	t.Logf("engine=%s migrated table, dirty=[units], zero persisted, peer team_id=84 retained in row and after-commit", d)

	forged := merged
	forged.Units = 15
	forged.Deleted = sql.NullInt64{Valid: true, Int64: 1}
	if _, err := model.Dirty(merged, forged); err == nil {
		t.Fatal("accepted forged deletion marker")
	}
	out := db.Within(ctx, func(tx *transaction.Scope) error { return model.UpdateDirty(ctx, tx, merged, forged) })
	if out.State != transaction.RolledBack || out.Err == nil {
		t.Fatal("forged deletion", out)
	}
	row, err := model.Find(ctx, db, 1)
	if err != nil || row != want {
		t.Fatal("forged update changed row", row, err)
	}

	commit(func(tx *transaction.Scope) error { return model.Delete(ctx, tx, 1) })
	tombstone, err := model.WithDeleted().Find(ctx, db, 1)
	check(t, err)
	if !tombstone.Deleted.Valid {
		t.Fatal("missing tombstone")
	}
	edited = merged
	edited.Units = 99
	out = db.Within(ctx, func(tx *transaction.Scope) error { return model.WithDeleted().UpdateDirty(ctx, tx, merged, edited) })
	if out.State != transaction.RolledBack || !errors.Is(out.Err, sql.ErrNoRows) {
		t.Fatal("stale update", out)
	}
	row, err = model.WithDeleted().Find(ctx, db, 1)
	if err != nil || row != tombstone || len(updates) != 1 {
		t.Fatal("tombstone changed", row, updates, err)
	}
	check(t, db.RollbackFor(ctx, d, history, plan))
	t.Logf("engine=%s dirty write rejected forged deletion and stale tombstone edit; migration down passed", d)
}
