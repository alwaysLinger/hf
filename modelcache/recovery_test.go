package modelcache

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
)

func TestM37InvalidationRecovery(t *testing.T) {
	if os.Getenv("M37_LIVE") != "1" {
		t.Skip("requires disposable MySQL and Redis")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, closeDB, err := orderstore.Open()
	must(err)
	defer closeDB()
	db.SetMaxOpenConns(1)
	rc, closeRedis, err := orderstore.Cache()
	must(err)
	defer closeRedis()
	suffix := fmt.Sprint(time.Now().UnixNano())
	values, events := "m37_rows_"+suffix, "m37_events_"+suffix
	store, err := cache.New(rc, "m37_"+suffix)
	must(err)
	const key = "product:42"
	defer store.Delete(context.Background(), key)
	good, err := NewInvalidations(db, events, store.Delete)
	must(err)
	migrator, err := database.New(db)
	must(err)
	index, err := good.CacheKeyIndexMigration(2, "")
	must(err)
	plan := []database.Migration{good.Migration(1), index}
	history := "m37_history_" + suffix
	must(migrator.MigrateFor(ctx, database.MySQL, history, plan[:1]))
	defer db.ExecContext(context.Background(), "DROP TABLE "+history)
	defer db.ExecContext(context.Background(), "DROP TABLE "+events)
	_, err = db.ExecContext(ctx, "CREATE TABLE "+values+" (id INT PRIMARY KEY, revision INT) ENGINE=InnoDB")
	must(err)
	defer db.ExecContext(context.Background(), "DROP TABLE "+values)
	_, err = db.ExecContext(ctx, "INSERT INTO "+values+" VALUES (42,0)")
	must(err)
	router, err := database.NewRouter(db)
	must(err)
	memo, err := New(store, time.Minute, func(v entry) string { return v.ID }, func(id string) string { return "product:" + id })
	must(err)
	guarded, err := memo.WithInvalidations(good)
	must(err)
	calls := 0
	load := func(c context.Context, d database.Executor, id string) (entry, error) {
		calls++
		v := entry{ID: id}
		err := d.QueryRowContext(c, "SELECT revision FROM "+values+" WHERE id=?", id).Scan(&v.Label)
		return v, err
	}
	read := func(m *Model[entry, string], want string) {
		t.Helper()
		v, err := m.Find(ctx, router.Session(), "42", load)
		if err != nil || v.Label != want {
			t.Fatalf("read %+v err=%v want revision %s", v, err, want)
		}
	}
	read(guarded, "0")
	read(guarded, "0")
	if calls != 1 {
		t.Fatal("clean cache missed", calls)
	}
	// The writer's Redis connection fails. Readers can still reach the old value.
	dead, disconnect, err := orderstore.Cache()
	must(err)
	offline, err := cache.New(dead, "m37_"+suffix)
	must(err)
	must(disconnect())
	failed, err := NewInvalidations(db, events, offline.Delete)
	must(err)
	writes := 0
	update := func(q *Invalidations) transaction.Outcome {
		return router.Session().Within(ctx, func(tx *transaction.Scope) error {
			writes++
			if _, err := tx.ExecContext(ctx, "UPDATE "+values+" SET revision=revision+1 WHERE id=42"); err != nil {
				return err
			}
			return q.Enqueue(ctx, tx, key)
		})
	}
	for range 2 {
		out := update(failed)
		if out.State != transaction.Committed || out.Err == nil {
			t.Fatalf("expected delivery error after commit: %+v", out)
		}
	}
	// Upgrade an already populated outbox with duplicate pending keys.
	must(migrator.MigrateFor(ctx, database.MySQL, history, plan))
	read(memo, "0")
	read(guarded, "2")
	if n, err := failed.Replay(ctx, 1); err == nil || n != 0 {
		t.Fatal("failed replay acknowledged", n, err)
	}
	for i, want := range []int{1, 1, 0} {
		if i == 1 {
			// Revert only the index while one event is still pending.
			must(migrator.RollbackFor(ctx, database.MySQL, history, plan))
		}
		n, err := good.Replay(ctx, 1)
		if err != nil || n != want {
			t.Fatal("replay", n, err)
		}
		read(guarded, "2")
	}
	if calls != 4 || writes != 2 {
		t.Fatal("unexpected refill or business replay", calls, writes)
	}
	t.Log("two committed mutations, old cache bypassed, two events acknowledged, empty replay, clean hit")
	// Pause an older fill across a commit and successful compensation.
	must(store.Delete(ctx, key))
	_, err = guarded.Find(ctx, router.Session(), "42", func(c context.Context, d database.Executor, id string) (entry, error) {
		v, e := load(c, d, id)
		must(e)
		if v.Label != "2" {
			t.Fatal(v)
		}
		out := update(failed)
		if out.State != transaction.Committed || out.Err == nil {
			t.Fatal(out)
		}
		if n, e := good.Replay(ctx, 1); e != nil || n != 1 {
			t.Fatal(n, e)
		}
		return v, nil
	})
	if !errors.Is(err, cache.ErrLost) {
		t.Fatal("late fill accepted", err)
	}
	read(guarded, "3")
	if writes != 3 {
		t.Fatal("unexpected mutations", writes)
	}
	t.Run("sparse lookups", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		exec := func(stmt string) {
			t.Helper()
			if _, err := db.ExecContext(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		exec("INSERT INTO " + events + ` (event_id, cache_key)
WITH RECURSIVE numbers(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM numbers WHERE n<99)
SELECT CONCAT('e',100*a.n+b.n), CONCAT('k',100*a.n+b.n) FROM numbers a CROSS JOIN numbers b`)
		if err := migrator.MigrateFor(ctx, database.MySQL, history, plan); err != nil {
			t.Fatal(err)
		}
		exec("ANALYZE TABLE " + events)
		var n int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+events).Scan(&n); err != nil || n != 10000 {
			t.Fatal(n, err)
		}
		for _, key := range []string{"k9999", "absent"} {
			found, err := good.hasPending(ctx, key)
			if err != nil || found != (key == "k9999") {
				t.Fatal(key, found, err)
			}
			var tree string
			if err := db.QueryRowContext(ctx, "EXPLAIN ANALYZE SELECT EXISTS (SELECT 1 FROM "+good.table+" WHERE cache_key=?)", []byte(key)).Scan(&tree); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(tree, events) || !strings.Contains(tree, "hf_cache_key") || !strings.Contains(strings.ToLower(tree), "index lookup") {
				t.Fatalf("unexpected lookup for %s: %s", key, tree)
			}
		}
	})
	_, err = db.ExecContext(ctx, "RENAME TABLE "+events+" TO "+events+"_offline")
	must(err)
	defer db.ExecContext(context.Background(), "DROP TABLE "+events+"_offline")
	if _, err = guarded.Find(ctx, router.Session(), "42", load); err == nil {
		t.Fatal("cache hit hid unavailable outbox")
	}
	t.Log("late refill rejected, fresh revision=3, outbox check failure surfaced")
}

func TestM37InvalidationGuards(t *testing.T) {
	writer := new(sql.DB)
	foreign, _ := database.NewRouter(new(sql.DB))
	q, err := NewInvalidations(writer, "events", func(context.Context, string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	memo := new(Model[entry, string])
	memo.key = func(id string) string { return id }
	for _, bad := range []*Invalidations{nil, {}} {
		if _, err := memo.WithInvalidations(bad); err == nil {
			t.Fatal("missing outbox accepted")
		}
	}
	guarded, err := memo.WithInvalidations(q)
	if err != nil || memo.outbox != nil {
		t.Fatal("original model changed", err)
	}
	for _, key := range []string{"", string(make([]byte, 513))} {
		if _, err := q.hasPending(t.Context(), key); err == nil {
			t.Fatal("invalid key accepted")
		}
	}
	_, err = guarded.Find(t.Context(), foreign.Session(), "1", func(context.Context, database.Executor, string) (entry, error) {
		t.Fatal("foreign writer reached loader")
		return entry{}, nil
	})
	if err == nil {
		t.Fatal("foreign writer accepted")
	}
}
