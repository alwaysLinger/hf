// bridge emits one machine-readable observation per process. Only the disposable fixture is used.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/interop/orderstore"
	"github.com/hyperf/hf/queue/outbox"
	"github.com/redis/go-redis/v9"
	"os"
	"runtime"
	"strings"
	"time"
)

type M = map[string]any

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func input(v any) { must(json.NewDecoder(os.Stdin).Decode(v)) }
func send(v any)  { must(json.NewEncoder(os.Stdout).Encode(v)) }
func main() {
	c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	op := os.Args[1]
	if op == "cache" {
		cache(c)
		return
	}
	db, close, e := orderstore.Open()
	must(e)
	defer close()
	switch op {
	case "init":
		buf, err := os.ReadFile("interop/orderstore/testdata/schema.sql")
		must(err)
		for _, q := range strings.Split(string(buf)+";"+outbox.Schema, ";") {
			if strings.TrimSpace(q) != "" {
				_, err = db.ExecContext(c, q)
				must(err)
			}
		}
		var v string
		must(db.QueryRowContext(c, "SELECT VERSION()").Scan(&v))
		send(M{"server": v, "go": runtime.Version()})
	case "write":
		var r orderstore.Record
		input(&r)
		must(orderstore.Insert(c, db, r))
		row, err := orderstore.Read(c, db, r.ID)
		must(err)
		send(row)
	case "read", "status":
		var a struct{ ID string }
		input(&a)
		row, err := orderstore.Read(c, db, a.ID)
		must(err)
		if op == "read" {
			send(row)
			return
		}
		n, sent := 0, 0
		must(db.QueryRowContext(c, "SELECT COUNT(*),COALESCE(SUM(sent),0) FROM m3_outbox WHERE order_id=?", a.ID).Scan(&n, &sent))
		send(M{"row": row, "outbox": n, "sent": sent})
	case "lines":
		var a []struct{ ID, Order, SKU string }
		input(&a)
		for _, r := range a {
			_, err := db.ExecContext(c, "INSERT INTO m3_lines(id,order_id,sku) VALUES(?,?,?)", r.ID, r.Order, r.SKU)
			must(err)
		}
		send(len(a))
	case "query":
		var f orderstore.Filter
		input(&f)
		p, err := orderstore.List(c, db, f)
		must(err)
		send(p)
	case "tx":
		tx(c, db)
	default:
		panic("unknown command")
	}
}
func cache(c context.Context) {
	var a struct {
		Op, Key string
		TTL     int
		Value   json.RawMessage
	}
	input(&a)
	if !strings.HasPrefix(a.Key, "m3:") || a.TTL < 0 {
		panic("bad key or ttl")
	}
	rc, close, e := orderstore.Cache()
	must(e)
	defer close()
	switch a.Op {
	case "set":
		must(rc.Set(c, a.Key, []byte(a.Value), time.Duration(a.TTL)*time.Second).Err())
	case "delete":
		must(rc.Del(c, a.Key).Err())
	case "get":
	default:
		panic("unsupported op")
	}
	raw, err := rc.Get(c, a.Key).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		panic(err)
	}
	ttl, err2 := rc.Do(c, "TTL", a.Key).Int64()
	must(err2)
	m := M{"raw": nil, "hit": false, "value": nil, "ttl": ttl}
	if err == nil {
		m["hit"] = true
		m["raw"] = raw
		m["value"] = json.RawMessage(raw)
	}
	send(m)
}
func tx(c context.Context, db *sql.DB) {
	var a struct {
		Mode   string
		Record orderstore.Record
	}
	input(&a)
	trace := []string{}
	hooks := []string{}
	add := func(v string) { trace = append(trace, v) }
	stop := errors.New("controlled rollback")
	post := errors.New("post-commit fault")
	outcome := transaction.Within(c, db, func(t *transaction.Scope) error {
		add("begin")
		if err := orderstore.Insert(c, t, a.Record); err != nil {
			return err
		}
		add("insert")
		t.AfterCommit(func(context.Context) error {
			add("commit")
			hooks = append(hooks, "outer")
			if a.Mode == "after_error" {
				add("callback_error")
				return post
			}
			return nil
		})
		switch a.Mode {
		case "rollback":
			return stop
		case "inner_rollback", "outer_rollback", "nested_commit":
			e := t.Nested(c, func(n *transaction.Scope) error {
				add("begin_inner")
				if _, err := n.ExecContext(c, "UPDATE m3_orders SET version=2 WHERE id=?", a.Record.ID); err != nil {
					return err
				}
				add("update")
				n.AfterCommit(func(context.Context) error { hooks = append(hooks, "inner"); return nil })
				if a.Mode == "inner_rollback" {
					return stop
				}
				return nil
			})
			if e == stop {
				add("rollback_inner")
			} else if e != nil {
				return e
			} else {
				add("commit_inner")
			}
			if a.Mode == "outer_rollback" {
				return stop
			}
		case "after_error", "commit":
		default:
			return fmt.Errorf("invalid mode %v", a.Mode)
		}
		return nil
	})
	if outcome.State == transaction.RolledBack && errors.Is(outcome.Err, stop) {
		add("rollback")
	} else if outcome.Err != nil && !errors.Is(outcome.Err, post) {
		panic(outcome.Err)
	}
	r, err := orderstore.Read(c, db, a.Record.ID)
	must(err)
	send(M{"trace": trace, "row": r, "hooks": hooks, "state": outcome.State})
}
