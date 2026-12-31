package database_test

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"

	"github.com/hyperf/hf/cache"
	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/orm/modelcache"
)

type entry struct{ ID, Title string }

// Only the private harness provisions this account and controls the replica.
func TestLiveReplica(t *testing.T) {
	if os.Getenv("M10_REPLICA") != "1" {
		t.Skip("requires the private two-server fixture")
	}
	pass := os.Getenv("M10_REPLICA_PASSWORD")
	if pass == "" {
		t.Fatal("missing fixture password")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	open := func(port string) *sql.DB {
		db, err := sql.Open("mysql", "hf_probe:"+pass+"@tcp(127.0.0.1:"+port+")/m10?timeout=3s&readTimeout=18s")
		check(err)
		t.Cleanup(func() { db.Close() })
		return db
	}
	writer, reader := open("14306"), open("14307")
	var version string
	var a, b int
	check(writer.QueryRowContext(ctx, "SELECT VERSION(),@@server_id").Scan(&version, &a))
	check(reader.QueryRowContext(ctx, "SELECT @@server_id").Scan(&b))
	if a != 101 || b != 102 {
		t.Fatal("wrong fixture")
	}
	t.Logf("MySQL %s: source=%d replica=%d", version, a, b)
	route, err := database.NewRouter(writer, reader)
	check(err)
	exec := func(db *sql.DB, q string) { t.Helper(); _, e := db.ExecContext(ctx, q); check(e) }
	exec(writer, "CREATE TABLE replica_probe(id INT PRIMARY KEY, title VARCHAR(80)) ENGINE=InnoDB")
	cleanup := writer
	defer func() { cleanup.ExecContext(context.Background(), "DROP TABLE IF EXISTS replica_probe") }()
	exec(writer, "INSERT INTO replica_probe VALUES (1,'old')")
	await := func() {
		t.Helper()
		var n int
		var executed string
		check(writer.QueryRowContext(ctx, "SELECT @@GLOBAL.gtid_executed").Scan(&executed))
		check(reader.QueryRowContext(ctx, "SELECT WAIT_FOR_EXECUTED_GTID_SET(?, 15)", executed).Scan(&n))
		if n != 0 {
			t.Fatal("replication did not catch up")
		}
	}
	await()
	read := func(s *database.Session, want string) {
		t.Helper()
		var got string
		check(s.Reader().QueryRowContext(ctx, "SELECT title FROM replica_probe WHERE id=1").Scan(&got))
		if got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	read(route.Session(), "old")
	exec(reader, "STOP REPLICA SQL_THREAD")
	stopped := true
	defer func() {
		if stopped {
			reader.ExecContext(context.Background(), "START REPLICA SQL_THREAD")
		}
	}()
	current := route.Session()
	result := current.Within(ctx, func(tx *transaction.Scope) error {
		_, err := tx.ExecContext(ctx, "UPDATE replica_probe SET title='new' WHERE id=1")
		return err
	})
	if result.State != transaction.Committed || result.Err != nil {
		t.Fatal(result)
	}
	read(current, "new")
	read(route.Session(), "old")
	p, err := route.MySQLPosition(ctx)
	check(err)
	safe, err := route.SessionAfterMySQL(ctx, p)
	check(err)
	// Verify the server that actually executed SQL, not the concrete
	// executor returned by the positioned session.
	server := func(db database.Executor, want int) {
		t.Helper()
		var id int
		check(db.QueryRowContext(ctx, "SELECT @@server_id").Scan(&id))
		if id != want {
			t.Fatalf("routed to server %d, want %d", id, want)
		}
	}
	if !safe.BypassCache() {
		t.Fatal("expected writer fallback to bypass cache")
	}
	server(safe.Reader(), a)
	read(safe, "new")
	// A closed client makes an accidental cache read immediately observable.
	rc := redis.NewClient(&redis.Options{Addr: "127.0.0.1:16379"})
	check(rc.Close())
	st, err := cache.New(rc, "replica")
	check(err)
	memo, err := modelcache.New(st, time.Minute, func(v entry) string { return v.ID }, func(k string) string { return k })
	check(err)
	modelRead := func(s *database.Session, want int) {
		t.Helper()
		v, err := memo.Find(ctx, s, "1", func(c context.Context, db database.Executor, id string) (entry, error) {
			server(db, want)
			v := entry{ID: id}
			e := db.QueryRowContext(c, "SELECT title FROM replica_probe WHERE id=?", id).Scan(&v.Title)
			return v, e
		})
		if err != nil || v.Title != "new" {
			t.Fatal(v, err)
		}
	}
	modelRead(safe, a)
	t.Log("SQL thread stopped: replica=old, sticky=new, positioned=new via source")
	exec(reader, "START REPLICA SQL_THREAD")
	stopped = false
	await()
	fresh, err := route.SessionAfterMySQL(ctx, p)
	check(err)
	if !fresh.BypassCache() {
		t.Fatal("expected caught-up reader and cache bypass")
	}
	read(fresh, "new")
	modelRead(fresh, b)
	t.Log("positioned model loader verified source fallback and replica recovery with Redis closed")
	server(safe.Reader(), a) // The original fallback remains sticky.
	t.Log("SQL thread resumed: positioned=new via replica, shared cache bypassed")

	if os.Getenv("M22_SWITCH") != "1" {
		return
	}
	exec(reader, "STOP REPLICA")
	exec(writer, "SET GLOBAL super_read_only = ON")
	exec(reader, "SET GLOBAL read_only = OFF")
	cleanup = reader
	if _, err := route.MySQLPosition(ctx); err == nil {
		t.Fatal("sampled a demoted writer")
	}
	if s, err := route.SessionAfterMySQL(ctx, p); err == nil || s != nil {
		t.Fatal("accepted position on demoted writer")
	}
	promoted, err := database.NewRouter(reader, writer)
	check(err)
	if s, err := promoted.SessionAfterMySQL(ctx, p); err == nil || s != nil {
		t.Fatal("reused position after promotion")
	}
	exec(reader, "UPDATE replica_probe SET title='promoted' WHERE id=1")
	read(promoted.Session(), "new")
	next, err := promoted.MySQLPosition(ctx)
	check(err)
	positioned, err := promoted.SessionAfterMySQL(ctx, next)
	check(err)
	server(positioned.Reader(), b)
	if !positioned.BypassCache() {
		t.Fatal("positioned session did not bypass the cache")
	}
	read(positioned, "promoted")
	only, err := database.NewRouter(reader)
	check(err)
	point, err := only.MySQLPosition(ctx)
	check(err)
	direct, err := only.SessionAfterMySQL(ctx, point)
	check(err)
	server(direct.Reader(), b)
	if !direct.BypassCache() {
		t.Fatal("primary-only routing")
	}
	read(direct, "promoted")
	t.Log("M22 promotion: old position rejected, stale=new, positioned=promoted, primary-only=promoted")

	t.Run("TestM37PositionSwitch", func(t *testing.T) {
		for _, old := range []*database.Session{safe, fresh} {
			for _, db := range []database.Executor{old.Reader(), old.Primary()} {
				var title string
				err := db.QueryRowContext(ctx, "SELECT title FROM replica_probe WHERE id=1").Scan(&title)
				if err == nil || title != "" {
					t.Errorf("pre-switch session returned %q after promotion: %v", title, err)
				}
			}
			calls := 0
			out := old.Within(ctx, func(*transaction.Scope) error { calls++; return nil })
			if out.State != transaction.RolledBack || out.Err == nil || calls != 0 {
				t.Errorf("stale transaction: calls=%d outcome=%v", calls, out)
			}
		}
		calls, hooks := 0, 0
		out := positioned.Within(ctx, func(tx *transaction.Scope) error {
			calls++
			tx.AfterCommit(func(context.Context) error { hooks++; return nil })
			_, err := tx.ExecContext(ctx, "UPDATE replica_probe SET title=CONCAT(title, '!') WHERE id=1")
			return err
		})
		if out.State != transaction.Committed || out.Err != nil || calls != 1 || hooks != 1 {
			t.Fatalf("recovery: calls=%d hooks=%d outcome=%v", calls, hooks, out)
		}
		var title string
		err := positioned.Reader().QueryRowContext(ctx, "SELECT title FROM replica_probe WHERE id=1").Scan(&title)
		if err != nil || title != "promoted!" || writer.Stats().InUse != 0 || reader.Stats().InUse != 0 {
			t.Fatal("new position or connection release", title, err, writer.Stats(), reader.Stats())
		}
		t.Log("pre-switch fallback and replica sessions rejected, stale callbacks=0, new position: committed once, hooks=1, in_use=0")
	})
}
