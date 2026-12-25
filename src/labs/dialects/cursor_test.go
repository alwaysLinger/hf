package dialects

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/data"
	"github.com/hyperf/hyperf-go/src/database"
)

const pgLab = "host=127.0.0.1 port=15432 dbname=postgres user=labadmin sslmode=disable connect_timeout=4"

func TestCursorSQLite(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	check(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	exerciseCursor(t, db, database.SQLite)
}

func TestCursorMySQL(t *testing.T) {
	if os.Getenv("M27_LIVE") != "1" {
		t.Skip("requires disposable MySQL")
	}
	db, closeDB, err := data.Open()
	check(t, err)
	defer closeDB()
	exerciseCursor(t, db, database.MySQL)
}

func TestCursorPostgreSQL(t *testing.T) {
	if os.Getenv("M27_LIVE") != "1" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := sql.Open("postgres", pgLab)
	check(t, err)
	defer db.Close()
	exerciseCursor(t, db, database.PostgreSQL)
}

func exerciseCursor(t *testing.T, db *sql.DB, dialect database.Dialect) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	table := fmt.Sprintf("cursor_%d", time.Now().UnixNano())
	_, err := db.ExecContext(ctx, "CREATE TABLE "+table+" (id BIGINT PRIMARY KEY, label VARCHAR(20))")
	check(t, err)
	defer db.ExecContext(context.Background(), "DROP TABLE "+table)
	repo, err := database.NewRepositoryFor(dialect, database.Model[team]{
		Table: table, Key: "id", Columns: []string{"label"},
		Values: func(row team) []any { return []any{row.Label} },
		Dest:   func(row *team) []any { return []any{&row.ID, &row.Label} },
	})
	check(t, err)
	_, err = db.ExecContext(ctx, "INSERT INTO "+table+" VALUES (1,'10'),(2,'10'),(3,'10'),(4,'20'),(5,NULL),(6,'30')")
	check(t, err)
	page := func(q database.Query, b *database.Cursor, backwards, more bool, want ...int64) {
		t.Helper()
		items, extra, err := repo.CursorPage(ctx, db, q, b, backwards, 2)
		check(t, err)
		var ids []int64
		for _, item := range items {
			ids = append(ids, item.ID)
		}
		if extra != more || !slices.Equal(ids, want) {
			t.Fatalf("got %v more=%t, want %v more=%t", ids, extra, want, more)
		}
	}
	q := database.Query{}.Where("id", "<", 6).OrderBy("label", false)
	page(q, nil, false, true, 1, 2)
	// A write lands ahead of the boundary between page reads.
	_, err = db.ExecContext(ctx, "INSERT INTO "+table+" VALUES (0,'05')")
	check(t, err)
	page(q, &database.Cursor{Value: "10", Key: 2}, false, false, 3, 4)
	page(q, &database.Cursor{Value: "10", Key: 3}, true, true, 1, 2)
	page(q, &database.Cursor{Value: "20", Key: 4}, false, false)
	desc := q.OrderBy("label", true)
	page(desc, nil, false, true, 4, 1)
	page(desc, &database.Cursor{Value: "10", Key: 1}, false, true, 2, 3)
	page(desc, &database.Cursor{Value: "10", Key: 2}, true, false, 4, 1)
	page(database.Query{}, &database.Cursor{Key: 3}, true, true, 1, 2)
	page(database.Query{}.Where("id", "<", 5), nil, true, true, 3, 4)
	t.Log("forward/backward, ties, NULL exclusion and insertion before cursor verified", dialect)
}
