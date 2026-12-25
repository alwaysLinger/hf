package modelcache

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
	db, closeDB, err := data.Open()
	must(err)
	defer closeDB()
	db.SetMaxOpenConns(1)
	rc, closeRedis, err := data.Cache()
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
	_, err = db.ExecContext(ctx, good.Migration(1).Up)
	must(err)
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
	dead, disconnect, err := data.Cache()
	must(err)
	offline, err := cache.New(dead, "m37_"+suffix)
	must(err)
	must(disconnect())
	failed, err := NewInvalidations(db, events, offline.Delete)
	must(err)
	writes := 0
	update := func(q *Invalidations) data.Outcome {
		return router.Session().Within(ctx, func(tx *data.Scope) error {
			writes++
			if _, err := tx.ExecContext(ctx, "UPDATE "+values+" SET revision=revision+1 WHERE id=42"); err != nil {
				return err
			}
			return q.Enqueue(ctx, tx, key)
		})
	}
	for range 2 {
		out := update(failed)
		if out.State != data.Committed || out.Err == nil {
			t.Fatalf("expected delivery error after commit: %+v", out)
		}
	}
	read(memo, "0")
	read(guarded, "2")
	if n, err := failed.Replay(ctx, 1); err == nil || n != 0 {
		t.Fatal("failed replay acknowledged", n, err)
	}
	for _, want := range []int{1, 1, 0} {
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
		if out.State != data.Committed || out.Err == nil {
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
