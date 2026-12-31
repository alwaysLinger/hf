package orderstore

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"github.com/go-sql-driver/mysql"
	"github.com/hyperf/hf/database/transaction"
	"os"
	"testing"
)

func TestOrderContract(t *testing.T) {
	r := Record{ID: "9007199254740993", Tenant: "shop", PlacedAt: "2024-02-29 03:04:05.123456", Amount: "1.0000", Payload: json.RawMessage(`{"a":1,"b":{}}`), Version: 1}
	if !r.Valid() {
		t.Fatal(r)
	}
	b := r
	b.Payload = json.RawMessage(`{"b":{},"a":1}`)
	if !r.Same(b) {
		t.Fatal("object key order")
	}
	for _, v := range []string{`{"a":true,"b":{}}`, `{"a":1,"b":[]}`, `{"a":"1","b":{}}`} {
		b.Payload = json.RawMessage(v)
		if r.Same(b) {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"0", "01", "-1", "18446744073709551616"} {
		b = r
		b.ID = v
		if b.Valid() {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"1.2", "1e3", "-0.0000", "99999999999999999.9999"} {
		b = r
		b.Amount = v
		if b.Valid() {
			t.Fatal(v)
		}
	}
	if _, _, e := (Filter{Limit: 101}).Build(); e == nil {
		t.Fatal("unbounded page")
	}
}

type lostAck struct{ driver.Connector }
type lostConn struct{ driver.Conn }
type lostTx struct{ driver.Tx }

func (l lostAck) Connect(c context.Context) (driver.Conn, error) {
	x, e := l.Connector.Connect(c)
	if e != nil {
		return nil, e
	}
	return lostConn{x}, nil
}
func (l lostConn) Begin() (driver.Tx, error) {
	x, e := l.Conn.Begin()
	if e != nil {
		return nil, e
	}
	return lostTx{x}, nil
}

var lost = errors.New("injected error after successful driver Commit")

func (l lostTx) Commit() error {
	if e := l.Tx.Commit(); e != nil {
		return e
	}
	return lost
}
func live(t *testing.T) (context.Context, *sql.DB) {
	t.Helper()
	if os.Getenv("M3_LIVE") != "1" {
		t.Skip("requires the local m3test schema")
	}
	db, done, e := Open()
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { done() })
	return context.Background(), db
}
func sample(id string) Record {
	return Record{ID: id, Tenant: "ack", Amount: "9.0000", PlacedAt: "2026-01-01 00:00:00.000001", Payload: json.RawMessage("{}"), Version: 1}
}
func TestLostCommitReply(t *testing.T) {
	c, reader := live(t)
	port := os.Getenv("M3_DB_PORT")
	if port == "" {
		port = "13306"
	}
	cfg, e := mysql.ParseDSN("m3:m3test@tcp(127.0.0.1:" + port + ")/m3test")
	if e != nil {
		t.Fatal(e)
	}
	base, e := mysql.NewConnector(cfg)
	if e != nil {
		t.Fatal(e)
	}
	db := sql.OpenDB(lostAck{base})
	defer db.Close()
	row := sample("780")
	called := false
	o := transaction.Within(c, db, func(tx *transaction.Scope) error {
		tx.AfterCommit(func(context.Context) error { called = true; return nil })
		if e := Insert(c, tx, row); e != nil {
			return e
		}
		_, e := tx.ExecContext(c, "INSERT INTO m3_outbox(order_id,tenant) VALUES(?,?)", row.ID, row.Tenant)
		return e
	})
	if o.State != transaction.Unknown || !errors.Is(o.Err, lost) || called {
		t.Fatal(o.State, o.Err, called)
	}
	actual, e := Read(c, reader, row.ID)
	if e != nil || actual == nil || !actual.Same(row) {
		t.Fatal(actual, e)
	}
	var sent int
	if e := reader.QueryRowContext(c, "SELECT sent FROM m3_outbox WHERE order_id=?", row.ID).Scan(&sent); e != nil || sent != 0 {
		t.Fatal(sent, e)
	}
	t.Log("Injected driver error after real commit. Outcome unknown, callback skipped, row durable, outbox pending.")
}
func TestPanicAndCancellation(t *testing.T) {
	c, db := live(t)
	func() {
		defer func() {
			if recover() != "before" {
				t.Fatal("missing panic")
			}
		}()
		transaction.Within(c, db, func(s *transaction.Scope) error {
			if e := Insert(c, s, sample("781")); e != nil {
				t.Fatal(e)
			}
			panic("before")
		})
	}()
	if got, e := Read(c, db, "781"); e != nil || got != nil {
		t.Fatal(got, e)
	}
	o := transaction.Within(c, db, func(s *transaction.Scope) error {
		s.AfterCommit(func(context.Context) error { panic("after") })
		return Insert(c, s, sample("782"))
	})
	if o.State != transaction.Committed || o.Err == nil {
		t.Fatal(o)
	}
	if got, e := Read(c, db, "782"); e != nil || got == nil {
		t.Fatal(got, e)
	}
	already, cancel := context.WithCancel(c)
	cancel()
	if o := transaction.Within(already, db, func(s *transaction.Scope) error { t.Fatal("canceled transaction ran"); return nil }); o.State != transaction.NotStarted {
		t.Fatal(o)
	}
}
func TestNestedPanic(t *testing.T) {
	c, db := live(t)
	calls := 0
	o := transaction.Within(c, db, func(s *transaction.Scope) error {
		if e := Insert(c, s, sample("783")); e != nil {
			return e
		}
		func() {
			defer func() {
				if recover() != "inner" {
					t.Fatal("missing inner panic")
				}
			}()
			_ = s.Nested(c, func(n *transaction.Scope) error {
				n.AfterCommit(func(context.Context) error { calls++; return nil })
				if e := Insert(c, n, sample("784")); e != nil {
					t.Fatal(e)
				}
				panic("inner")
			})
		}()
		return nil
	})
	if o.State != transaction.Committed || o.Err != nil || calls != 0 {
		t.Fatal(o, calls)
	}
	for _, id := range []string{"783", "784"} {
		got, e := Read(c, db, id)
		if e != nil || (got == nil) != (id == "784") {
			t.Fatal(got, e)
		}
	}
}
