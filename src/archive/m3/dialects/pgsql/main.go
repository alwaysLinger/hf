package main

import (
	"database/sql"
	"encoding/json"
	_ "github.com/lib/pq"
	"os"
	"runtime"
	"strings"
)

type row struct {
	ID    int64   `json:"id"`
	Title string  `json:"title"`
	Note  *string `json:"note"`
	Price string  `json:"price"`
	Time  string  `json:"local_time"`
	Kind  string  `json:"kind"`
}
type session interface {
	QueryRow(string, ...any) *sql.Row
	Exec(string, ...any) (sql.Result, error)
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func connect(tz string) *sql.DB {
	db, err := sql.Open("postgres", "host=127.0.0.1 port=15432 dbname=postgres sslmode=disable timezone="+tz)
	must(err)
	db.SetMaxOpenConns(1)
	must(db.Ping())
	return db
}
func query[T any](s session, q string, args ...any) T {
	var v T
	must(s.QueryRow(q, args...).Scan(&v))
	return v
}
func add(s session) int64 {
	return query[int64](s, "INSERT INTO go_orders (title,note,price,placed_at,meta) VALUES ($1,$2,$3,$4,$5) RETURNING id", "订购 O'Neil", nil, "12345678901234.5600", "2026-12-24T01:02:03.123456+08:00", `{"e":{}}`)
}
func rows(db *sql.DB, table string) []row {
	rs, err := db.Query("SELECT id,title,note,price::text,to_char(placed_at, 'YYYY-MM-DD HH24:MI:SS.USOF'),jsonb_typeof(meta->'e') FROM " + table + " ORDER BY id")
	must(err)
	defer rs.Close()
	result := []row{}
	for rs.Next() {
		var v row
		must(rs.Scan(&v.ID, &v.Title, &v.Note, &v.Price, &v.Time, &v.Kind))
		result = append(result, v)
	}
	must(rs.Err())
	return result
}
func main() {
	one := connect("UTC")
	defer one.Close()
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if os.Args[1] == "read" {
		must(enc.Encode(rows(one, "php_orders")))
		return
	}
	other := connect("Asia/Shanghai")
	defer other.Close()
	ddl, err := os.ReadFile("schema.sql")
	must(err)
	_, err = one.Exec(strings.ReplaceAll(string(ddl), "php_orders", "go_orders"))
	must(err)
	p := map[string]any{}
	p["returning"] = add(one)
	p["utc"] = rows(one, "go_orders")
	p["shanghai"] = rows(other, "go_orders")
	tx, err := one.Begin()
	must(err)
	p["isolation"] = query[string](tx, "SHOW transaction_isolation")
	stmt := "UPDATE go_orders SET note=$1 WHERE id=1"
	q := "SELECT note FROM go_orders WHERE id=1"
	_, err = tx.Exec(stmt, "outer")
	must(err)
	p["uncommitted"] = []*string{query[*string](tx, q), query[*string](other, q)}
	_, err = tx.Exec("SAVEPOINT inner_write")
	must(err)
	_, err = tx.Exec(stmt, "inner")
	must(err)
	p["nested"] = query[string](tx, q)
	_, err = tx.Exec("ROLLBACK TO SAVEPOINT inner_write")
	must(err)
	p["after_savepoint"] = query[string](tx, q)
	must(tx.Commit())
	p["other_after_commit"] = query[string](other, q)
	tx, err = one.Begin()
	must(err)
	p["rolled_back_id"] = add(tx)
	must(tx.Rollback())
	p["rows_after_rollback"] = query[int](other, "SELECT count(*) FROM go_orders")
	p["next_id"] = add(one)
	p["final"] = rows(one, "go_orders")
	must(enc.Encode(map[string]any{"go": runtime.Version(), "postgres": query[string](one, "SHOW server_version"), "cases": p}))
}
