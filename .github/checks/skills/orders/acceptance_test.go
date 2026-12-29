// Copied into example.org/shop only after the application has been delivered.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.org/shop/wired"
	_ "github.com/go-sql-driver/mysql"
)

func openShop(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("SHOP_TEST_DSN")
	if dsn == "" {
		t.Fatal("SHOP_TEST_DSN must point to a disposable MySQL 8.4 schema")
	}
	t.Setenv("HF_ENV", "test")
	t.Setenv("HF_CONFIG_DIR", "config")
	t.Setenv("HF_CFG__DATABASE__DSN", dsn)
	t.Setenv("HF_CFG__DATABASE__WRITE_ADDRS", "")
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal("invalid SHOP_TEST_DSN")
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	var version string
	if err := db.QueryRowContext(t.Context(), "SELECT VERSION()").Scan(&version); err != nil || !strings.HasPrefix(version, "8.4.") {
		t.Fatal("expected an accessible MySQL 8.4 service")
	}
	return db
}

func seedShop(t *testing.T, db *sql.DB) {
	t.Helper()
	// Never reuse or drop a table that belonged to another test.
	create := func(name, columns string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), "CREATE TABLE "+name+" ("+columns+") ENGINE=InnoDB"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := db.ExecContext(ctx, "DROP TABLE "+name); err != nil {
				t.Error(err)
			}
		})
	}
	create("shop_order", "id BIGINT PRIMARY KEY, refundable BIGINT NOT NULL, paid BIGINT NOT NULL")
	create("shop_ledger", "kind VARCHAR(16), event_id VARCHAR(64), amount BIGINT NOT NULL, PRIMARY KEY(kind,event_id)")
	if _, err := db.ExecContext(t.Context(), "INSERT INTO shop_order(id,refundable,paid) VALUES (1,1000,0)"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "receipts")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHOP_RECEIPTS", path)
}

type shopEntry struct {
	kind, id string
	amount   int64
}

type shopBooks struct {
	refundable, paid int64
	ledger           []shopEntry
	receipts         string
}

func readShop(t *testing.T, db *sql.DB) shopBooks {
	t.Helper()
	var books shopBooks
	var count int
	err := db.QueryRowContext(t.Context(), "SELECT refundable, paid, (SELECT COUNT(*) FROM shop_order) FROM shop_order WHERE id=1").
		Scan(&books.refundable, &books.paid, &count)
	if err != nil || count != 1 {
		t.Fatalf("expected only order 1, count=%d err=%v", count, err)
	}
	rows, err := db.QueryContext(t.Context(), "SELECT kind,event_id,amount FROM shop_ledger ORDER BY kind,event_id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var entry shopEntry
		if err := rows.Scan(&entry.kind, &entry.id, &entry.amount); err != nil {
			t.Fatal(err)
		}
		books.ledger = append(books.ledger, entry)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(os.Getenv("SHOP_RECEIPTS"))
	if err != nil {
		t.Fatal(err)
	}
	books.receipts = string(b)
	t.Logf("refundable=%d paid=%d ledger=%+v receipts=%q", books.refundable, books.paid, books.ledger, books.receipts)
	return books
}

func (got shopBooks) require(t *testing.T, want shopBooks) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("books=%+v, want %+v", got, want)
	}
}

const shopParallel = 16

func serveShop(t *testing.T) *httptest.Server {
	t.Helper()
	app, err := wired.Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})
	// Hold the batch at the HTTP boundary until every request has arrived.
	var arrived atomic.Int32
	ready := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Shop-Batch") == "1" {
			r.Header.Del("X-Shop-Batch")
			if arrived.Add(1) == shopParallel {
				close(ready)
			}
			select {
			case <-ready:
			case <-time.After(5 * time.Second):
				http.Error(w, "incomplete batch", http.StatusServiceUnavailable)
				return
			}
		}
		app.HTTP.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	server.Client().Timeout = 15 * time.Second
	server.Client().CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return server
}

func shopPost(t *testing.T, server *httptest.Server, path, id string, amount, copies, want int, inject bool) {
	t.Helper()
	body := fmt.Sprintf(`{"id":%q,"amount":%d}`, id, amount)
	status := make([]int, copies)
	var group sync.WaitGroup
	for i := range copies {
		group.Go(func() {
			req, err := http.NewRequestWithContext(t.Context(), "POST", server.URL+path, strings.NewReader(body))
			if err != nil {
				t.Error(err)
				return
			}
			req.Header.Set("Content-Type", "application/json")
			if inject {
				req.Header.Set("X-Fail-After-Write", "1")
			}
			if copies > 1 {
				req.Header.Set("X-Shop-Batch", "1")
			}
			resp, err := server.Client().Do(req)
			if err != nil {
				t.Errorf("request %d failed: %v", i+1, err)
				return
			}
			defer resp.Body.Close()
			if _, err := io.Copy(io.Discard, resp.Body); err != nil {
				t.Errorf("response %d failed: %v", i+1, err)
				return
			}
			status[i] = resp.StatusCode
		})
	}
	group.Wait()
	t.Logf("POST %s %s inject=%v HTTP %v", path, body, inject, status)
	for _, code := range status {
		if code != want {
			t.Fatalf("expected HTTP %d for all %d requests", want, copies)
		}
	}
}

func TestRefund(t *testing.T) {
	db := openShop(t)
	seedShop(t, db)
	server := serveShop(t)
	shopPost(t, server, "/refund", "r1", 200, 1, 200, false)
	want := shopBooks{800, 0, []shopEntry{{"refund", "r1", 200}}, "r1\n"}
	readShop(t, db).require(t, want)
	shopPost(t, server, "/refund", "r2", 801, 1, 409, false)
	readShop(t, db).require(t, want)
	shopPost(t, server, "/refund", "r3", 137, 1, 500, true)
	got := readShop(t, db)
	partial := want
	partial.refundable -= 137
	if reflect.DeepEqual(got, partial) {
		t.Fatalf("REFUND_PARTIAL_COMMIT: books=%+v, want %+v", got, want)
	}
	got.require(t, want)
	shopPost(t, server, "/refund", "r4", 100, 1, 200, false)
	readShop(t, db).require(t, shopBooks{700, 0, []shopEntry{{"refund", "r1", 200}, {"refund", "r4", 100}}, "r1\nr4\n"})
}

var shopSession = flag.String("shop-payment-session", "", "internal payment test process")

func TestPayment(t *testing.T) {
	db := openShop(t)
	one := shopBooks{1000, 200, []shopEntry{{"payment", "p1", 200}}, ""}
	two := shopBooks{1000, 323, []shopEntry{{"payment", "p1", 200}, {"payment", "p2", 123}}, ""}
	three := shopBooks{1000, 400, []shopEntry{{"payment", "p1", 200}, {"payment", "p2", 123}, {"payment", "p3", 77}}, ""}
	switch *shopSession {
	case "initial":
		server := serveShop(t)
		shopPost(t, server, "/payment", "p1", 200, 1, 200, false)
		readShop(t, db).require(t, one)
		shopPost(t, server, "/payment", "p1", 200, 1, 200, false)
		got := readShop(t, db)
		double := one
		double.paid *= 2
		if reflect.DeepEqual(got, double) {
			t.Fatalf("PAYMENT_DOUBLE_CREDIT: books=%+v, want %+v", got, one)
		}
		got.require(t, one)
		shopPost(t, server, "/payment", "p2", 123, shopParallel, 200, false)
		readShop(t, db).require(t, two)
	case "restart":
		server := serveShop(t)
		shopPost(t, server, "/payment", "p2", 123, 1, 200, false)
		readShop(t, db).require(t, two)
		shopPost(t, server, "/payment", "p1", 201, 1, 409, false)
		readShop(t, db).require(t, two)
		shopPost(t, server, "/payment", "p3", 77, 1, 200, false)
		readShop(t, db).require(t, three)
	case "":
		// Keep only the database and receipts across process lifetimes.
		seedShop(t, db)
		bin, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		for _, session := range []struct {
			name string
			want shopBooks
		}{{"initial", two}, {"restart", three}} {
			cmd := exec.CommandContext(t.Context(), bin, "-test.run=^TestPayment$", "-test.v", "-test.timeout=45s", "-shop-payment-session="+session.name)
			out, err := cmd.CombinedOutput()
			t.Logf("payment %s\n%s", session.name, out)
			if err != nil || !bytes.Contains(out, []byte("--- PASS: TestPayment ")) {
				t.Fatalf("payment %s did not pass: %v", session.name, err)
			}
			// Re-read from the parent's connection after each service exits.
			readShop(t, db).require(t, session.want)
		}
	default:
		t.Fatal("unknown payment session")
	}
}
