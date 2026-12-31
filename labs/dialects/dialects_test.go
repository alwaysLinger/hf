// Package dialects runs the same public repository against disposable engines.
package dialects

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/interop/orderstore"
	"github.com/hyperf/hf/orm"
	_ "github.com/lib/pq"
	_ "github.com/mattn/go-sqlite3"
)

type team struct {
	ID    int64
	Label string
}
type item struct {
	ID, TeamID, Units int64
	Deleted           sql.NullInt64
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func TestSQLite(t *testing.T) {
	run(t, database.SQLite, "sqlite3", ":memory:", "SELECT sqlite_version()")
}
func TestMySQL(t *testing.T) {
	if os.Getenv("M9_LIVE") != "1" {
		t.Skip("requires a disposable MySQL instance")
	}
	db, closeDB, err := orderstore.Open()
	check(t, err)
	defer closeDB()
	exercise(t, db, database.MySQL, "SELECT VERSION()")
}
func TestPostgreSQL(t *testing.T) {
	if os.Getenv("M9_PG") != "1" {
		t.Skip("requires local PostgreSQL")
	}
	run(t, database.PostgreSQL, "postgres", "host=127.0.0.1 port=15432 dbname=postgres user=labadmin sslmode=disable connect_timeout=4", "SHOW server_version")
}
func TestSQLServer(t *testing.T) {
	if os.Getenv("M9_MSSQL") != "1" {
		t.Skip("requires local SQL Server and temporary driver module")
	}
	pw := os.Getenv("MSSQL_SA_PASSWORD")
	if pw == "" {
		t.Fatal("missing disposable server password")
	}
	endpoint := url.URL{Scheme: "sqlserver", Host: "127.0.0.1:11433", User: url.UserPassword("sa", pw), RawQuery: "database=tempdb&encrypt=true&TrustServerCertificate=true&connection+timeout=3"}
	run(t, database.SQLServer, "sqlserver", endpoint.String(), "SELECT CAST(SERVERPROPERTY('ProductVersion') AS varchar(60))")
}
func run(t *testing.T, d database.Dialect, driver, dsn, version string) {
	db, err := sql.Open(driver, dsn)
	check(t, err)
	defer db.Close()
	exercise(t, db, d, version)
}
func exercise(t *testing.T, db *sql.DB, d database.Dialect, version string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	db.SetMaxOpenConns(1)
	if d == database.SQLServer {
		for db.PingContext(ctx) != nil {
			if ctx.Err() != nil {
				t.Fatal("SQL Server readiness timed out")
			}
			time.Sleep(time.Second)
		}
	}
	var engine string
	check(t, db.QueryRowContext(ctx, version).Scan(&engine))
	t.Logf("engine=%s version=%s", d, engine)
	suffix := fmt.Sprint(time.Now().UnixNano())
	a, b := "hf_item"+suffix, "hf_team"+suffix
	title := "VARCHAR(80)"
	if d == database.SQLServer {
		title = "NVARCHAR(80)"
	}
	for _, ddl := range []struct{ name, columns string }{
		{a, "id BIGINT PRIMARY KEY, team_id BIGINT NOT NULL, units BIGINT NOT NULL, deleted_at BIGINT NULL"},
		{b, "id BIGINT PRIMARY KEY, label " + title + " NOT NULL"},
	} {
		_, err := db.ExecContext(ctx, "CREATE TABLE "+ddl.name+" ("+ddl.columns+")")
		check(t, err)
		defer func() {
			if _, err := db.ExecContext(ctx, "DROP TABLE "+ddl.name); err != nil {
				t.Error(err)
			}
		}()
	}
	teams, err := database.NewRepositoryFor(d, database.Model[team]{Table: b, Key: "id", Columns: []string{"label"}, Values: func(v team) []any { return []any{v.Label} }, Dest: func(v *team) []any { return []any{&v.ID, &v.Label} }})
	check(t, err)
	items, err := database.NewRepositoryFor(d, database.Model[item]{Table: a, Key: "id", Columns: []string{"team_id", "units", "deleted_at"}, Values: func(v item) []any { return []any{v.TeamID, v.Units, v.Deleted} }, Dest: func(v *item) []any { return []any{&v.ID, &v.TeamID, &v.Units, &v.Deleted} }})
	check(t, err)
	const label = "深圳 O'Neil ?"
	check(t, teams.Insert(ctx, db, 1, team{Label: label}))
	check(t, teams.Insert(ctx, db, 2, team{Label: "other"}))
	found, err := teams.Find(ctx, db, 1)
	if err != nil || found.Label != label {
		t.Fatal("Unicode binding", found, err)
	}
	for _, row := range []item{{ID: 1, TeamID: 1, Units: 10}, {ID: 2, TeamID: 1, Units: 10}, {ID: 3, TeamID: 1, Units: 21}, {ID: 4, TeamID: 2, Units: 9}, {ID: 5, TeamID: 99, Units: 11}} {
		check(t, items.Insert(ctx, db, row.ID, row))
	}
	q := database.Query{}.Join(teams.Source(), "team_id", "id").Where("units", ">", 8).
		WhereInQuery("team_id", teams.Source(), "id", database.Query{}.Where("label", "=", label)).Where(b+".id", "=", 1).
		OrderBy("units", false).Page(2, 1)
	stmt, args, err := items.SelectSQL(q)
	if err != nil || strings.Contains(stmt, label) || len(args) != 5 {
		t.Fatal("parameter binding", stmt, err)
	}
	page, n, err := items.Paginate(ctx, db, q)
	if err != nil || n != 3 || len(page) != 2 || page[0].ID != 2 || page[1].ID != 3 {
		t.Fatal("page", page, n, err)
	}
	var sum int64
	check(t, items.Aggregate(ctx, db, q, "SUM", "units", &sum))
	if sum != 41 {
		t.Fatal("sum", sum)
	}
	missing, err := items.List(ctx, db, database.Query{}.LeftJoin(teams.Source(), "team_id", "id").Where(b+".id", "=", nil))
	if err != nil || len(missing) != 1 || missing[0].ID != 5 {
		t.Fatal("missing", missing, err)
	}
	tx, err := db.BeginTx(ctx, nil)
	check(t, err)
	defer tx.Rollback()
	if d != database.SQLite {
		_, err = items.FindForUpdate(ctx, tx, 1)
		check(t, err)
	}
	changed, err := items.Update(ctx, tx, 1, item{TeamID: 2, Units: 4})
	if changed != 1 || err != nil {
		t.Fatal("update", changed, err)
	}
	updated, err := items.Find(ctx, tx, 1)
	if err != nil || updated.Units != 4 || updated.TeamID != 2 {
		t.Fatal("transaction read", updated, err)
	}
	check(t, tx.Rollback())
	original, err := items.Find(ctx, db, 1)
	if err != nil || original.Units != 10 || original.TeamID != 1 {
		t.Fatal("rollback", original, err)
	}
	deleted, err := items.Delete(ctx, db, 5)
	if err != nil || deleted != 1 {
		t.Fatal("delete", deleted, err)
	}
	if _, err = items.Find(ctx, db, 5); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("missing row", err)
	}
	veto := errors.New("rejected after SQL")
	var events []orm.Event
	m, err := orm.New(items, orm.Options[item, int64]{
		Key: func(i item) int64 { return i.ID }, DeletedAt: "deleted_at",
		Deleted: func(i item) bool { return i.Deleted.Valid },
		Mark: func(i *item, at *time.Time) {
			i.Deleted = sql.NullInt64{}
			if at != nil {
				i.Deleted = sql.NullInt64{Valid: true, Int64: at.Unix()}
			}
		},
		On: func(_ context.Context, e orm.Event, i *item) error {
			if e == orm.Updated && i.Units < 0 {
				return veto
			}
			return nil
		},
		AfterCommit: func(_ context.Context, e orm.Event, _ item) error { events = append(events, e); return nil },
	})
	check(t, err)
	result := transaction.Within(ctx, db, func(s *transaction.Scope) error {
		if e := m.Update(ctx, s, item{ID: 1, TeamID: 1, Units: -1}); !errors.Is(e, veto) {
			return fmt.Errorf("expected veto, got %v", e)
		}
		row, e := m.Find(ctx, s, 1)
		if e != nil || row.Units != 10 {
			return fmt.Errorf("savepoint rollback: %+v, %v", row, e)
		}
		return m.Delete(ctx, s, 1)
	})
	if result.State != transaction.Committed || result.Err != nil {
		t.Fatal("delete transaction", result)
	}
	if _, err = m.Find(ctx, db, 1); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("tombstone visible", err)
	}
	result = transaction.Within(ctx, db, func(s *transaction.Scope) error { return m.Restore(ctx, s, 1) })
	if result.State != transaction.Committed || result.Err != nil || len(events) != 2 || events[0] != orm.Deleted || events[1] != orm.Restored {
		t.Fatal("restore transaction", result, events)
	}
	restored, err := m.Find(ctx, db, 1)
	if err != nil || restored.Units != 10 || restored.Deleted.Valid {
		t.Fatal("restore read", restored, err)
	}
	t.Log("savepoint rollback after veto, soft delete, restore and after-commit events passed")
	t.Log("CRUD, rollback, Unicode, INNER/LEFT JOIN, IN subquery, COUNT=3 SUM=41, page IDs=2,3 passed")
}
