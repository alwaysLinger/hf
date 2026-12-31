package app

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/hftest/fake"
	"github.com/hyperf/hf/queue/outbox"
)

// Exercise the handbook's outbox.go with a real transaction and a recording
// publisher. The separate test-outbox suite checks Redis Streams and restarts.
func TestRefundReceipt(t *testing.T) {
	if os.Getenv("HF_EXAMPLES_MYSQL") != "1" {
		t.Skip("requires an empty, dedicated MySQL on 127.0.0.1:13306")
	}
	db, err := sql.Open("mysql", "m3:m3test@tcp(127.0.0.1:13306)/m3test?timeout=3s&readTimeout=5s&writeTimeout=5s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	count := func(query string, want int) {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, query).Scan(&n); err != nil || n != want {
			t.Fatalf("%s: got %d, want %d, err=%v", query, n, want, err)
		}
	}
	count("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()", 0)
	create := func(name, ddl string) {
		t.Helper()
		// Never adopt an existing table, even if a second test starts here.
		if _, err := db.ExecContext(ctx, strings.Replace(ddl, "CREATE TABLE IF NOT EXISTS", "CREATE TABLE", 1)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := db.Exec("DROP TABLE " + name); err != nil {
				t.Error(err)
			}
		})
	}
	create("hf_jobs", outbox.Schema)
	create("refunds", "CREATE TABLE refunds (id VARBINARY(200) PRIMARY KEY, cents BIGINT NOT NULL) ENGINE=InnoDB")
	create("notices", "CREATE TABLE notices (job_id VARBINARY(255) PRIMARY KEY) ENGINE=InnoDB")

	// A collision in the journal occurs after the business INSERT. Both
	// writes must roll back without changing the original journal entry.
	if _, err := db.ExecContext(ctx, "INSERT INTO hf_jobs(job_id,envelope,state) VALUES('refund-taken','{}','done')"); err != nil {
		t.Fatal(err)
	}
	if result := recordRefund(ctx, db, "taken", 500); result.State != transaction.RolledBack || result.Err == nil {
		t.Fatalf("collision: %+v", result)
	}
	count("SELECT COUNT(*) FROM refunds", 0)
	count("SELECT COUNT(*) FROM hf_jobs WHERE job_id='refund-taken' AND state='done' AND envelope='{}'", 1)

	if result := recordRefund(ctx, db, "42", 500); result.State != transaction.Committed || result.Err != nil {
		t.Fatalf("refund: %+v", result)
	}
	count("SELECT COUNT(*) FROM refunds WHERE id='42' AND cents=500", 1)
	count("SELECT COUNT(*) FROM hf_jobs WHERE job_id='refund-42' AND state='pending'", 1)
	count("SELECT COUNT(*) FROM notices", 0)
	p := fake.NewPublisher(nil)
	if n, err := relayRefunds(ctx, db, p); err != nil || n != 1 {
		t.Fatal("relay", n, err)
	}
	messages := p.Published()
	if err := p.Verify(); err != nil || len(messages) != 1 || messages[0].ID != "refund-42" {
		t.Fatal("publication", err, messages)
	}
	deliver := refundHandler(db)
	conflict := messages[0]
	conflict.Payload = []byte(`"other"`)
	if err := deliver(ctx, conflict); !errors.Is(err, outbox.ErrMismatch) {
		t.Fatalf("changed payload: %v", err)
	}
	count("SELECT COUNT(*) FROM notices", 0)
	// Lose the acknowledgment after the first commit. Redelivery must
	// succeed without repeating the SQL effect.
	for range 2 {
		if err := deliver(ctx, messages[0]); err != nil {
			t.Fatal(err)
		}
	}
	count("SELECT COUNT(*) FROM hf_jobs WHERE job_id='refund-42' AND state='done' AND sends=1", 1)
	count("SELECT COUNT(*) FROM notices WHERE job_id='refund-42'", 1)
}
