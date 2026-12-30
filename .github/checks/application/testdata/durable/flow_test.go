package main

import (
	"database/sql"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"example.org/shop/modules/app"
	"example.org/shop/wired"
	"github.com/hyperf/hf/di"
	"github.com/hyperf/hf/hftest"
	"github.com/hyperf/hf/queue"
)

func orderApp(t *testing.T) *hftest.Client {
	t.Setenv("HF_ENV", "test")
	t.Setenv("HF_CONFIG_DIR", "config")
	t.Setenv("HF_CFG__DATABASE__DSN", fixtureDSN)
	t.Setenv("HF_CFG__DATABASE__WRITE_ADDRS", "")
	return hftest.New(t, wired.Build)
}

func requestRefund(t *testing.T, c *hftest.Client, id, version, amount int, body string) int {
	t.Helper()
	target := fmt.Sprintf("/orders/%d/refund/%d", id, amount)
	req := httptest.NewRequestWithContext(t.Context(), "PATCH", target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", fmt.Sprintf(`"%d"`, version))
	req.Header.Set("Idempotency-Key", "refund-1")
	return c.Do(req).Code
}

func checkBooks(t *testing.T, db *sql.DB, committed bool) {
	t.Helper()
	n := 0
	if committed {
		n = 1
	}
	checkNumber(t, db, "SELECT COUNT(*) FROM app_orders WHERE balance=100 AND version=1 AND enabled=1", 52-n)
	checkNumber(t, db, "SELECT COUNT(*) FROM app_orders WHERE id=1 AND tenant=7 AND balance=75 AND version=2 AND enabled=0", n)
	checkNumber(t, db, "SELECT COUNT(*) FROM app_refunds", 5+n)
	checkNumber(t, db, "SELECT COUNT(*) FROM app_refunds WHERE id='refund-1' AND tenant=7 AND order_id=1 AND amount=25 AND deleted_at IS NULL", n)
	var jobs int
	requireOK(t, db.QueryRow("SELECT COUNT(*) FROM hf_jobs").Scan(&jobs))
	if jobs != n {
		t.Fatalf("MISSING_OUTBOX: got %d jobs, want %d", jobs, n)
	}
	if committed {
		var raw []byte
		requireOK(t, db.QueryRow("SELECT envelope FROM hf_jobs WHERE job_id='refund-1'").Scan(&raw))
		msg, err := queue.Decode(raw)
		requireOK(t, err)
		if msg.ID != "refund-1" || msg.Name != "refund.notify" || string(msg.Payload) != `{"order":1,"amount":25}` {
			t.Fatalf("wrong refund message: %s", raw)
		}
	}
}

func TestOrderFlow(t *testing.T) {
	const patch = `{"enabled":false}`
	if os.Getenv("DURABLE_PHASE") == "order-commit" {
		t.Log("worker order-commit")
		if code := requestRefund(t, orderApp(t), 1, 1, 25, patch); code != 201 {
			t.Fatal("commit request", code)
		}
		os.Exit(73)
	}
	db := fixtureDB(t)
	seedOrders(t, db)
	c := orderApp(t)
	for _, tc := range []struct {
		name        string
		id, version int
		body        string
		want        int
	}{
		{"TENANT_GUARD", 51, 1, patch, 409},
		{"VERSION_GUARD", 1, 2, patch, 409},
		{"DELETED_GUARD", 52, 1, patch, 409},
		{"MISSING_ENABLED", 1, 1, "{}", 422},
		{"EXTRA_TENANT", 1, 1, `{"enabled":false,"tenant":8}`, 400},
	} {
		if code := requestRefund(t, c, tc.id, tc.version, 25, tc.body); code != tc.want {
			t.Fatalf("%s: HTTP %d, want %d", tc.name, code, tc.want)
		}
		checkBooks(t, db, false)
	}
	probe, err := di.Get[*app.RefundProbe](c.App().Container)
	requireOK(t, err)
	probe.Abort = true
	if code := requestRefund(t, c, 1, 1, 25, patch); code != 500 || !probe.RolledBack {
		t.Fatal("rollback", code)
	}
	probe.Abort = false
	checkBooks(t, db, false)
	checkNumber(t, db, "SELECT COUNT(*) FROM refund_effects", 0)
	runWorker(t, "TestOrderFlow", "order-commit", "", 73)
	checkBooks(t, db, true)
	// Same key and payload reuse the committed result, even with the old version.
	if code := requestRefund(t, c, 1, 1, 25, patch); code != 200 {
		t.Fatal("replay", code)
	}
	if code := requestRefund(t, c, 1, 1, 26, patch); code != 409 {
		t.Fatal("payload conflict", code)
	}
	checkBooks(t, db, true)
	checkNumber(t, db, "SELECT COUNT(*) FROM refund_effects", 0)
	reconcileOrders(t, db)
	recoverNotification(t, db, "refund-1")
	checkBooks(t, db, true)
	checkNumber(t, db, "SELECT COUNT(*) FROM refund_effects", 1)
	t.Log("refund 25, balance 75, one receipt and one effect after restart and redelivery")
}
