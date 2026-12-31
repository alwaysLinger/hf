package dialects

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/cache"
	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/interop/orderstore"
	"github.com/hyperf/hf/orm/modelcache"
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
	client, closeRedis, err := orderstore.Cache()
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
	var schema string
	check(t, db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema))
	migrator, err := database.New(db)
	check(t, err)
	index, err := q.CacheKeyIndexMigration(2, schema)
	check(t, err)
	plan := []database.Migration{q.Migration(1), index}
	history := name + "_history"
	check(t, migrator.MigrateFor(ctx, database.PostgreSQL, history, plan[:1]))
	defer db.ExecContext(context.Background(), "DROP TABLE "+history)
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
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		if _, err := tx.ExecContext(ctx, "UPDATE "+rows+" SET label='new' WHERE id=1"); err != nil {
			return err
		}
		return failed.Enqueue(ctx, tx, key(1))
	})
	if out.State != transaction.Committed || !errors.Is(out.Err, failure) {
		t.Fatalf("expected committed mutation with pending deletion: %+v", out)
	}
	check(t, migrator.MigrateFor(ctx, database.PostgreSQL, history, plan))
	read(guarded, 1, "new", 3)
	read(base, 1, "old", 3)      // Bypass left the stale entry untouched.
	read(guarded, 2, "other", 3) // Match the entire BYTEA key, including bytes after NUL.
	check(t, migrator.RollbackFor(ctx, database.PostgreSQL, history, plan))
	n, err := q.Replay(ctx, 1)
	check(t, err)
	if n != 1 {
		t.Fatalf("acknowledged %d events, want 1", n)
	}
	read(guarded, 1, "new", 4)
	read(guarded, 1, "new", 4)
	t.Log("PostgreSQL BYTEA pending key bypassed Redis, sibling hit, replay=1, fresh refill and hit")
	t.Run("schema rollback", func(t *testing.T) {
		// Both schemas contain the same table and index names. Roll back the
		// second one while the first precedes it on the search path.
		tx, err := db.BeginTx(ctx, nil)
		check(t, err)
		defer tx.Rollback()
		exec := func(stmt string) {
			t.Helper()
			_, err := tx.ExecContext(ctx, stmt)
			check(t, err)
		}
		first, second := "mc_"+name+"_a", "mc_"+name+"_b"
		for _, s := range []string{first, second} {
			exec("CREATE SCHEMA " + s)
			exec("SET LOCAL search_path TO " + s)
			exec(q.Migration(1).Up)
		}
		exec("SET LOCAL search_path TO " + first + "," + second)
		left, err := q.CacheKeyIndexMigration(2, first)
		check(t, err)
		right, err := q.CacheKeyIndexMigration(2, second)
		check(t, err)
		counts := func(wantSecond int) {
			t.Helper()
			var a, b int
			check(t, tx.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE schemaname=$2), count(*) FILTER (WHERE schemaname=$3)
FROM pg_catalog.pg_indexes WHERE tablename=$1 AND indexdef LIKE '%(cache_key)%'`, name, first, second).Scan(&a, &b))
			if a != 1 || b != wantSecond {
				t.Fatal("unexpected schema index counts", a, b)
			}
		}
		exec(left.Up)
		exec(right.Up)
		counts(1)
		exec(right.Down)
		counts(0)
	})
	t.Run("sparse lookups", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		_, err := db.ExecContext(ctx, "INSERT INTO "+name+` (event_id,cache_key)
SELECT 'e'||n, convert_to('k'||n,'UTF8') FROM generate_series(0,9999) AS n`)
		check(t, err)
		check(t, migrator.MigrateFor(ctx, database.PostgreSQL, history, plan))
		_, err = db.ExecContext(ctx, "ANALYZE "+name)
		check(t, err)
		var n int
		check(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+name).Scan(&n))
		if n != 10000 {
			t.Fatal(n)
		}
		sql := "SELECT EXISTS (SELECT 1 FROM " + name + " WHERE cache_key=$1)"
		for _, key := range []string{"k9999", "absent"} {
			var found bool
			check(t, db.QueryRowContext(ctx, sql, []byte(key)).Scan(&found))
			if found != (key == "k9999") {
				t.Fatal(key, found)
			}
			var tree string
			check(t, db.QueryRowContext(ctx, "EXPLAIN (ANALYZE, TIMING OFF, FORMAT JSON) "+sql, []byte(key)).Scan(&tree))
			if !strings.Contains(tree, name) || !strings.Contains(tree, "hf_cache_key_") || !strings.Contains(tree, `"Index Cond"`) || strings.Contains(tree, "Seq Scan") {
				t.Fatalf("unexpected lookup for %s: %s", key, tree)
			}
		}
	})
}
