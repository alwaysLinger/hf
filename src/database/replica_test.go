package database_test

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/huangdijia/hyperf-go/src/cache"
	"github.com/huangdijia/hyperf-go/src/data"
	"github.com/huangdijia/hyperf-go/src/database"
	"github.com/huangdijia/hyperf-go/src/modelcache"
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
	defer writer.ExecContext(context.Background(), "DROP TABLE IF EXISTS replica_probe")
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
	result := current.Within(ctx, func(tx *data.Scope) error {
		_, err := tx.ExecContext(ctx, "UPDATE replica_probe SET title='new' WHERE id=1")
		return err
	})
	if result.State != data.Committed || result.Err != nil {
		t.Fatal(result)
	}
	read(current, "new")
	read(route.Session(), "old")
	p, err := route.MySQLPosition(ctx)
	check(err)
	safe, err := route.SessionAfterMySQL(ctx, p)
	check(err)
	if safe.Reader() != writer || !safe.BypassCache() {
		t.Fatal("expected writer fallback")
	}
	read(safe, "new")
	// A closed client makes an accidental cache read immediately observable.
	rc := redis.NewClient(&redis.Options{Addr: "127.0.0.1:16379"})
	check(rc.Close())
	st, err := cache.New(rc, "replica")
	check(err)
	memo, err := modelcache.New(st, time.Minute, func(v entry) string { return v.ID }, func(k string) string { return k })
	check(err)
	modelRead := func(s *database.Session, want *sql.DB) {
		t.Helper()
		v, err := memo.Find(ctx, s, "1", func(c context.Context, db database.Executor, id string) (entry, error) {
			if db != want {
				t.Fatal("wrong model reader")
			}
			v := entry{ID: id}
			e := db.QueryRowContext(c, "SELECT title FROM replica_probe WHERE id=?", id).Scan(&v.Title)
			return v, e
		})
		if err != nil || v.Title != "new" {
			t.Fatal(v, err)
		}
	}
	modelRead(safe, writer)
	t.Log("SQL thread stopped: replica=old, sticky=new, positioned=new via source")
	exec(reader, "START REPLICA SQL_THREAD")
	stopped = false
	await()
	fresh, err := route.SessionAfterMySQL(ctx, p)
	check(err)
	if fresh.Reader() != reader || !fresh.BypassCache() {
		t.Fatal("expected caught-up reader and cache bypass")
	}
	read(fresh, "new")
	modelRead(fresh, reader)
	t.Log("positioned model loader verified source fallback and replica recovery with Redis closed")
	if safe.Reader() != writer {
		t.Fatal("fallback changed during session")
	}
	t.Log("SQL thread resumed: positioned=new via replica, shared cache bypassed")
}
