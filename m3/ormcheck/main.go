package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

type M = map[string]any

func must(e error) {
	if e != nil {
		panic(e)
	}
}

type model struct {
	conn      *sql.Conn
	ctx       context.Context
	log       []string
	listeners map[string]func(string)
}

func (m *model) register(name string, listener func(string)) { m.listeners[name] = listener }
func (m *model) save(qty int, create bool) {
	stmt, event := "UPDATE m3_orm_items SET qty=? WHERE id=1", "updated"
	if create {
		stmt, event = "INSERT INTO m3_orm_items(qty,id) VALUES(?,1)", "created"
	}
	r, e := m.conn.ExecContext(m.ctx, stmt, qty)
	must(e)
	n, e := r.RowsAffected()
	must(e)
	if n != 1 {
		panic("model write count")
	}
	m.log = append(m.log, "hook."+event)
	for _, fn := range m.listeners {
		fn(event)
	}
}
func (m *model) take() []string { out := m.log; m.log = []string{}; return out }
func url(i int) string          { return fmt.Sprintf("/?page=%d", i) }
func (m *model) page(min, page int) M {
	const size = 2
	var total int
	must(m.conn.QueryRowContext(m.ctx, "SELECT COUNT(*) FROM m3_orm_items WHERE id>?", min).Scan(&total))
	off := (page - 1) * size
	last := max(1, (total+size-1)/size)
	data := []M{}
	rows, e := m.conn.QueryContext(m.ctx, "SELECT id,qty FROM m3_orm_items WHERE id>? ORDER BY id LIMIT ? OFFSET ?", min, size, off)
	must(e)
	defer rows.Close()
	for rows.Next() {
		var id, qty int
		must(rows.Scan(&id, &qty))
		data = append(data, M{"id": id, "qty": qty})
	}
	must(rows.Err())
	out := M{"current_page": page, "last_page": last, "data": data, "from": nil, "to": nil, "total": total, "has_more": page < last, "per_page": size, "path": "/", "first_page_url": url(1), "last_page_url": url(last), "next_page_url": nil, "prev_page_url": nil}
	if page < last {
		out["next_page_url"] = url(page + 1)
	}
	if page > 1 {
		out["prev_page_url"] = url(page - 1)
	}
	if len(data) > 0 {
		out["from"] = off + 1
		out["to"] = off + len(data)
	}
	return out
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, e := sql.Open("mysql", "m3:m3test@tcp(127.0.0.1:13306)/m3test?timeout=3s")
	must(e)
	defer db.Close()
	c, e := db.Conn(ctx)
	must(e)
	defer c.Close()
	_, e = c.ExecContext(ctx, "CREATE TEMPORARY TABLE m3_orm_items(id INT PRIMARY KEY, qty INT)")
	must(e)
	m := model{conn: c, ctx: ctx, listeners: map[string]func(string){}}
	for i := 0; i < 2; i++ {
		m.register("stock", func(name string) { m.log = append(m.log, "listener."+name) })
	}
	m.save(10, true)
	insert := m.take()
	m.save(11, false)
	update := m.take()
	r, e := c.ExecContext(ctx, "UPDATE m3_orm_items SET qty=12 WHERE id=1")
	must(e)
	n, e := r.RowsAffected()
	must(e)
	bulk := m.take()
	_, e = c.ExecContext(ctx, "INSERT INTO m3_orm_items VALUES (4,40),(3,30),(5,50),(2,20)")
	must(e)
	pages := []M{}
	for _, v := range [][2]int{{0, 1}, {0, 2}, {0, 3}, {0, 4}, {99, 1}} {
		pages = append(pages, m.page(v[0], v[1]))
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	must(enc.Encode(M{"go": runtime.Version(), "result": M{"registrations": len(m.listeners), "insert": insert, "update": update, "bulk": bulk, "count": n, "pages": pages}}))
}
