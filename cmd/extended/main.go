// Scope: a schema round trip for the pinned lab table and cache invalidation timing.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/interop/orderstore"
	"github.com/redis/go-redis/v9"
	"os"
	"strings"
	"time"
)

type M = map[string]any

func must(e error) {
	if e != nil {
		panic(e)
	}
}
func schema(c context.Context, db *sql.DB) M {
	var name, ddl string
	must(db.QueryRowContext(c, "SHOW CREATE TABLE m3_orders").Scan(&name, &ddl))
	prefix := "CREATE TABLE `m3_orders`"
	if !strings.HasPrefix(ddl, prefix) {
		panic("unexpected source")
	}
	// Only copy the one fixed lab table into a fresh name, never alter the source.
	copyDDL := "CREATE TABLE `m3_gocopy`" + strings.TrimPrefix(ddl, prefix)
	_, e := db.ExecContext(c, copyDDL)
	must(e)
	out := M{"source": ddl, "generated": copyDDL}
	for _, tbl := range []string{"m3_orders", "m3_gocopy", "m3_phpcopy"} {
		var table, sqlText string
		must(db.QueryRowContext(c, "SHOW CREATE TABLE "+tbl).Scan(&table, &sqlText))
		var micro int
		var v string
		must(db.QueryRowContext(c, "SELECT DATETIME_PRECISION FROM information_schema.columns WHERE table_schema=database() AND table_name=? AND column_name='placed_at'", tbl).Scan(&micro))
		if tbl != "m3_orders" {
			_, e = db.ExecContext(c, "INSERT INTO "+tbl+" (id,tenant,amount,placed_at,payload) VALUES (1,'schema','1234567890123456.7890','2024-02-29 12:00:00.123456','{}')")
			must(e)
			must(db.QueryRowContext(c, "SELECT DATE_FORMAT(placed_at,'%Y-%m-%d %H:%i:%s.%f') FROM "+tbl+" WHERE id=1").Scan(&v))
		}
		out[tbl] = M{"precision": micro, "ddl": sqlText, "value": v}
	}
	return out
}
func model(c context.Context, db *sql.DB, rc *redis.Client) M {
	log := M{}
	keys := func(i string) string { return "m3:tracked:" + i }
	for _, id := range []string{"810", "811", "812", "813"} {
		must(rc.Set(c, keys(id), 1, 120*time.Second).Err())
		defer rc.Del(c, keys(id))
	}
	deleted := []string{}
	obs := func(w orderstore.Reader, step, id string) {
		row, e := orderstore.Read(c, w, id)
		must(e)
		count, e := rc.Exists(c, keys(id)).Result()
		must(e)
		log[step] = M{"version": row.Version, "cached": count == 1, "deletes": append([]string{}, deleted...)}
	}
	change := func(t *transaction.Scope, id string) error {
		if _, e := t.ExecContext(c, "UPDATE m3_orders SET version=2 WHERE id=?", id); e != nil {
			return e
		}
		t.AfterCommit(func(c context.Context) error {
			deleted = append(deleted, id)
			return rc.Del(c, keys(id)).Err()
		})
		return nil
	}
	stop := errors.New("rollback")
	o := transaction.Within(c, db, func(t *transaction.Scope) error {
		if e := change(t, "810"); e != nil {
			return e
		}
		obs(t, "in_tx", "810")
		return stop
	})
	if o.State != transaction.RolledBack || !errors.Is(o.Err, stop) {
		panic(o)
	}
	obs(db, "rollback", "810")
	must(transaction.Within(c, db, func(t *transaction.Scope) error { return change(t, "811") }).Err)
	obs(db, "next_commit_old", "810")
	obs(db, "next_commit_new", "811")
	must(transaction.Within(c, db, func(t *transaction.Scope) error {
		e := t.Nested(c, func(n *transaction.Scope) error {
			if e := change(n, "812"); e != nil {
				return e
			}
			return stop
		})
		if e != stop {
			return e
		}
		return nil
	}).Err)
	obs(db, "savepoint_rollback", "812")
	_, e := db.ExecContext(c, "UPDATE m3_orders SET version=2 WHERE id=813")
	must(e)
	obs(db, "bulk", "813")
	return log
}
func main() {
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, close, e := orderstore.Open()
	must(e)
	defer close()
	rc, done, e := orderstore.Cache()
	must(e)
	defer done()
	out := M{"schema": schema(c, db), "model": model(c, db, rc)}
	if e = json.NewEncoder(os.Stdout).Encode(out); e != nil {
		panic(fmt.Sprint(e))
	}
}
