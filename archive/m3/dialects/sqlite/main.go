package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/mattn/go-sqlite3"
	"net/url"
	"os"
	"runtime"
)

type row struct {
	ID    int     `json:"id"`
	Title string  `json:"title"`
	Note  *string `json:"note"`
}
type queryer interface{ QueryRow(string, ...any) *sql.Row }

func must(err error) {
	if err != nil {
		panic(err)
	}
}

// One physical connection per handle. mode=rw preserves Hyperf's file existence check.
func connect(file string) (*sql.DB, error) {
	dsn := ":memory:"
	if file != ":memory:" {
		u := url.URL{Scheme: "file", Path: file}
		dsn = u.String() + "?mode=rw&_busy_timeout=35"
	}
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
func open(file string) *sql.DB { db, err := connect(file); must(err); return db }
func scalar(q queryer, stmt string) int {
	var n int
	must(q.QueryRow(stmt).Scan(&n))
	return n
}
func rows(db *sql.DB) []row {
	rs, err := db.Query("SELECT id, title, note FROM orders ORDER BY id")
	must(err)
	defer rs.Close()
	out := []row{}
	for rs.Next() {
		var r row
		must(rs.Scan(&r.ID, &r.Title, &r.Note))
		out = append(out, r)
	}
	must(rs.Err())
	return out
}
func main() {
	action, file := os.Args[1], os.Args[2]
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "    ")
	if action == "read" {
		db := open(file)
		defer db.Close()
		must(enc.Encode(rows(db)))
		return
	}
	a, b := open(":memory:"), open(":memory:")
	defer a.Close()
	defer b.Close()
	_, err := a.Exec("CREATE TABLE only_here(id INTEGER PRIMARY KEY)")
	must(err)
	probe := map[string]any{}
	exists := "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='only_here'"
	probe["memory_tables"] = []int{scalar(a, exists), scalar(b, exists)}
	_, err = connect(file)
	var code sqlite3.Error
	probe["missing_refused"] = errors.As(err, &code) && code.Code == sqlite3.ErrCantOpen
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(err)
	must(f.Close())
	one, other := open(file), open(file)
	defer one.Close()
	defer other.Close()
	_, err = one.Exec("CREATE TABLE orders(id INTEGER PRIMARY KEY, title TEXT NOT NULL, note TEXT NULL)")
	must(err)
	insert := "INSERT INTO orders (id,title,note) VALUES (?,?,?)"
	_, err = one.Exec(insert, 1, "订购 O'Neil", nil)
	must(err)
	tx, err := one.Begin()
	must(err)
	_, err = tx.Exec("ALTER TABLE orders ADD COLUMN scratch TEXT")
	must(err)
	_, err = tx.Exec(insert, 9, "discard", "discard")
	must(err)
	cols, count := "SELECT count(*) FROM pragma_table_info('orders')", "SELECT count(*) FROM orders"
	probe["during_ddl"] = []int{scalar(tx, cols), scalar(tx, count)}
	must(tx.Rollback())
	probe["after_ddl"] = []int{scalar(one, cols), scalar(one, count)}
	tx, err = one.Begin()
	must(err)
	_, err = tx.Exec("UPDATE orders SET note = ? WHERE id = ?", "not_visible", 1)
	must(err)
	probe["other_reads"] = rows(other)
	_, err = other.Exec(insert, 2, "blocked", "")
	if !errors.As(err, &code) {
		panic("SQLite busy error not observed")
	}
	probe["busy_code"] = int(code.Code)
	must(tx.Rollback())
	_, err = other.Exec(insert, 2, "second", "")
	must(err)
	probe["after_retry"] = rows(one)
	// A control case on a different path proves why mode=rw is necessary.
	nativePath := file + ".default"
	native, err := sql.Open("sqlite3", nativePath)
	must(err)
	must(native.Ping())
	must(native.Close())
	_, err = os.Stat(nativePath)
	created := err == nil
	v, _, _ := sqlite3.Version()
	must(enc.Encode(map[string]any{"go": runtime.Version(), "sqlite": v, "cases": probe, "default_created_missing": created}))
}
