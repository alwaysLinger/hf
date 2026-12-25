package dialects

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/cache"
	"github.com/hyperf/hyperf-go/src/data"
	"github.com/hyperf/hyperf-go/src/database"
	"github.com/hyperf/hyperf-go/src/modelcache"
)

func TestM37InvalidationsPostgreSQL(t *testing.T) {
	if os.Getenv("M37_LIVE") != "1" {
		t.Skip("requires disposable PostgreSQL and Redis")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", pgLab)
	check(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	reader, err := sql.Open("postgres", pgLab)
	check(t, err)
	defer reader.Close()
	router, err := database.NewRouter(db, reader)
	check(t, err)
	client, closeRedis, err := data.Cache()
	check(t, err)
	defer closeRedis()
	name := fmt.Sprintf("pg_pending_%d", time.Now().UnixNano())
	store, err := cache.New(client, name)
	check(t, err)
	key := func(id int64) string { return fmt.Sprintf("team\x00\xff%d", id) }
	defer store.Delete(context.Background(), key(1))
	defer store.Delete(context.Background(), key(2))

	q, err := modelcache.NewInvalidationsFor(database.PostgreSQL, db, name, store.Delete)
	check(t, err)
	_, err = db.ExecContext(ctx, q.Migration(1).Up)
	check(t, err)
	defer db.ExecContext(context.Background(), "DROP TABLE "+name)
	rows := name + "_teams"
	_, err = db.ExecContext(ctx, "CREATE TABLE "+rows+" (id BIGINT PRIMARY KEY, label TEXT NOT NULL)")
	check(t, err)
	defer db.ExecContext(context.Background(), "DROP TABLE "+rows)
	_, err = db.ExecContext(ctx, "INSERT INTO "+rows+" VALUES (1,'old'),(2,'other')")
	check(t, err)

	base, err := modelcache.New(store, time.Minute, func(v team) int64 { return v.ID }, key)
	check(t, err)
	guarded, err := base.WithInvalidations(q)
	check(t, err)
	loads := 0
	load := func(c context.Context, ex database.Executor, id int64) (team, error) {
		loads++
		if ex != db {
			return team{}, errors.New("expected primary pool")
		}
		var v team
		err := ex.QueryRowContext(c, "SELECT id,label FROM "+rows+" WHERE id=$1", id).Scan(&v.ID, &v.Label)
		return v, err
	}
	read := func(m *modelcache.Model[team, int64], id int64, label string, wantLoads int) {
		t.Helper()
		v, err := m.Find(ctx, router.Session(), id, load)
		check(t, err)
		if v.ID != id || v.Label != label || loads != wantLoads {
			t.Fatalf("got %+v loads=%d, want id=%d label=%q loads=%d", v, loads, id, label, wantLoads)
		}
	}
	read(guarded, 1, "old", 1)
	read(guarded, 2, "other", 2)

	// Fail the post-commit deletion only. Other readers can still hit Redis.
	failure := errors.New("injected deletion failure")
	failed, err := modelcache.NewInvalidationsFor(database.PostgreSQL, db, name, func(context.Context, string) error { return failure })
	check(t, err)
	out := data.Within(ctx, db, func(tx *data.Scope) error {
		if _, err := tx.ExecContext(ctx, "UPDATE "+rows+" SET label='new' WHERE id=1"); err != nil {
			return err
		}
		return failed.Enqueue(ctx, tx, key(1))
	})
	if out.State != data.Committed || !errors.Is(out.Err, failure) {
		t.Fatalf("expected committed mutation with pending deletion: %+v", out)
	}
	read(guarded, 1, "new", 3)
	read(base, 1, "old", 3)      // Bypass left the stale entry untouched.
	read(guarded, 2, "other", 3) // Match the entire BYTEA key, including bytes after NUL.
	n, err := q.Replay(ctx, 1)
	check(t, err)
	if n != 1 {
		t.Fatalf("acknowledged %d events, want 1", n)
	}
	read(guarded, 1, "new", 4)
	read(guarded, 1, "new", 4)
	t.Log("PostgreSQL BYTEA pending key bypassed Redis, sibling hit, replay=1, fresh refill and hit")
}
