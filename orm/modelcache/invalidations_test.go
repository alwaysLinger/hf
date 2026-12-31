package modelcache

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/cache"
	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/interop/orderstore"
)

func TestInvalidationBounds(t *testing.T) {
	drop := func(context.Context, string) error { return nil }
	for _, name := range []string{"", "a.b", "123", strings.Repeat("x", 65)} {
		if _, err := NewInvalidations(new(sql.DB), name, drop); err == nil {
			t.Fatal(name)
		}
	}
	q, err := NewInvalidations(new(sql.DB), "pending", drop)
	if err != nil || q.Migration(3).Down != "" {
		t.Fatal("migration must be irreversible", err)
	}
	for _, k := range []string{"", strings.Repeat("x", 513)} {
		if err := q.Enqueue(t.Context(), new(transaction.Scope), k); err == nil {
			t.Fatal("invalid key")
		}
	}
	for _, n := range []int{0, 1001} {
		if _, err := q.Replay(t.Context(), n); err == nil {
			t.Fatal("invalid batch")
		}
	}
}

func TestLiveInvalidations(t *testing.T) {
	if os.Getenv("M10_LIVE") != "1" {
		t.Skip("private MySQL and Redis")
	}
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	pool, closeDB, err := orderstore.Open()
	check(err)
	defer closeDB()
	pool.SetMaxOpenConns(1)
	rc, closeCache, err := orderstore.Cache()
	check(err)
	defer closeCache()
	suffix := os.Getenv("M10_EXIT_FIXTURE")
	crash := suffix != ""
	if !crash {
		suffix = fmt.Sprint(time.Now().UnixNano())
	}
	store, err := cache.New(rc, "m10_"+suffix)
	check(err)
	table := "m10_events_" + suffix
	q, err := NewInvalidations(pool, table, store.Delete)
	check(err)
	row := "m10_values_" + suffix
	if crash {
		// Another process must be able to recover even if the writer dies
		// after COMMIT but before the first call to Redis.
		out := transaction.Within(ctx, pool, func(tx *transaction.Scope) error {
			if _, e := tx.ExecContext(ctx, "UPDATE "+row+" SET v='new' WHERE id=1"); e != nil {
				return e
			}
			tx.AfterCommit(func(context.Context) error { os.Exit(23); return nil })
			return q.Enqueue(ctx, tx, "1")
		})
		t.Fatal("did not exit after commit", out)
	}
	sqlExec := func(s string) { t.Helper(); _, e := pool.ExecContext(ctx, s); check(e) }
	sqlExec(q.Migration(1).Up)
	defer pool.ExecContext(context.Background(), "DROP TABLE "+table)
	sqlExec("CREATE TABLE " + row + " (id INT PRIMARY KEY,v VARCHAR(32)) ENGINE=InnoDB")
	defer pool.ExecContext(context.Background(), "DROP TABLE "+row)
	sqlExec("INSERT INTO " + row + " VALUES (1,'old')")
	check(store.Set(ctx, "1", []byte("old"), time.Minute))
	defer store.Delete(context.Background(), "1")
	count := func(want int) {
		t.Helper()
		var n int
		check(pool.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n))
		if n != want {
			t.Fatal("pending", n, want)
		}
	}
	reject := errors.New("reject")
	out := transaction.Within(ctx, pool, func(tx *transaction.Scope) error {
		if e := q.Enqueue(ctx, tx, "1"); e != nil {
			return e
		}
		return reject
	})
	if out.State != transaction.RolledBack || !errors.Is(out.Err, reject) {
		t.Fatal(out)
	}
	out = transaction.Within(ctx, pool, func(tx *transaction.Scope) error {
		err := tx.Nested(ctx, func(s *transaction.Scope) error {
			if e := q.Enqueue(ctx, s, "1"); e != nil {
				return e
			}
			return reject
		})
		if !errors.Is(err, reject) {
			return errors.New("unexpected savepoint result")
		}
		return nil
	})
	if out.State != transaction.Committed || out.Err != nil {
		t.Fatal(out)
	}
	count(0)
	exe, err := os.Executable()
	check(err)
	proc := exec.CommandContext(ctx, exe, "-test.run=^TestLiveInvalidations$")
	proc.Env = append(os.Environ(), "M10_EXIT_FIXTURE="+suffix)
	log, err := proc.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 23 {
		t.Fatalf("unexpected child status %v %s", err, log)
	}
	count(1)
	var v string
	check(pool.QueryRowContext(ctx, "SELECT v FROM "+row+" WHERE id=1").Scan(&v))
	b, hit, err := store.Get(ctx, "1")
	check(err)
	if v != "new" || !hit || string(b) != "old" {
		t.Fatal("missing crash window", v, hit)
	}
	n, err := q.Replay(ctx, 10)
	check(err)
	if n != 1 {
		t.Fatal(n)
	}
	if _, hit, err = store.Get(ctx, "1"); err != nil || hit {
		t.Fatal("stale cache", err)
	}
	n, err = q.Replay(ctx, 10)
	check(err)
	if n != 0 {
		t.Fatal(n)
	}
	t.Log("writer exited after COMMIT: SQL=new Redis=old, replay deleted stale entry once; rollback and savepoint left no work")
	dead, closeDead, err := orderstore.Cache()
	check(err)
	offline, err := cache.New(dead, "m10_"+suffix)
	check(err)
	check(closeDead())
	unavailable, err := NewInvalidations(pool, table, offline.Delete)
	check(err)
	for range 2 {
		out = transaction.Within(ctx, pool, func(s *transaction.Scope) error { return unavailable.Enqueue(ctx, s, "1") })
		if out.State != transaction.Committed || out.Err == nil {
			t.Fatal("expected committed invalidation error", out)
		}
	}
	count(2)
	n, err = q.Replay(ctx, 1)
	check(err)
	if n != 1 {
		t.Fatal(n)
	}
	count(1)
	// Both workers fetch the same event before either can acknowledge it.
	ready := make(chan struct{}, 2)
	release := make(chan struct{})
	rival, err := NewInvalidations(pool, table, func(c context.Context, k string) error {
		ready <- struct{}{}
		select {
		case <-release:
			return store.Delete(c, k)
		case <-c.Done():
			return c.Err()
		}
	})
	check(err)
	type result struct {
		count int
		err   error
	}
	finished := make(chan result, 2)
	for range 2 {
		go func() { n, e := rival.Replay(ctx, 5); finished <- result{n, e} }()
	}
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("worker blocked")
		}
	}
	close(release)
	sum := 0
	for range 2 {
		r := <-finished
		check(r.err)
		sum += r.count
	}
	if sum != 1 {
		t.Fatal("duplicate ack", sum)
	}
	count(0)
	sqlExec("INSERT INTO " + table + " (event_id,cache_key) VALUES ('1','bad'), ('2','good')")
	broken, err := NewInvalidations(pool, table, func(c context.Context, k string) error {
		if k == "bad" {
			panic("observer failed")
		}
		return store.Delete(c, k)
	})
	check(err)
	if n, err = broken.Replay(ctx, 2); n != 1 || err == nil {
		t.Fatal("panic blocked unrelated key", n, err)
	}
	count(1)
	sqlExec("INSERT INTO " + table + " (event_id,cache_key) VALUES ('3','new')")
	n, err = q.Replay(ctx, 1)
	check(err)
	var next string
	check(pool.QueryRowContext(ctx, "SELECT cache_key FROM "+table).Scan(&next))
	if n != 1 || next != "new" {
		t.Fatal("retry starved by new work", next, n)
	}
	n, err = q.Replay(ctx, 1)
	check(err)
	count(0)
	t.Log("callback panic isolated, retained event retried before later arrivals")
	t.Log("closed Redis client retained two same-key events; bounded replay, two racing workers, one acknowledgement")
}

func TestOutboxDialect(t *testing.T) {
	forget := func(context.Context, string) error { return nil }
	for _, d := range []database.Dialect{database.SQLite, database.SQLServer, ""} {
		if _, err := NewInvalidationsFor(d, new(sql.DB), "events", forget); err == nil {
			t.Fatal("unexpected dialect", d)
		}
	}
	for _, name := range []string{"x.y", strings.Repeat("a", 64)} {
		if _, err := NewInvalidationsFor(database.PostgreSQL, new(sql.DB), name, forget); err == nil {
			t.Fatal(name)
		}
	}
	q, err := NewInvalidationsFor(database.PostgreSQL, new(sql.DB), "order", forget)
	if err != nil || q.param(2) != "$2" || q.Migration(1).Down != "" || !strings.Contains(q.Migration(1).Up, `"order"`) {
		t.Fatal(err)
	}
}
