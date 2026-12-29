package orders

import (
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRefundRollback(t *testing.T) {
	db := testDB(t)
	receipts := filepath.Join(t.TempDir(), "receipts")
	t.Setenv("SHOP_RECEIPTS", receipts)
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/refund", strings.NewReader(`{"id":"r1","amount":200}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Fail-After-Write", "1")
	if _, err := Refund(req, db); !errors.Is(err, errInjected) {
		t.Fatalf("expected injected failure, got %v", err)
	}
	var balance, entries int
	if err := db.QueryRow("SELECT refundable, (SELECT COUNT(*) FROM shop_ledger) FROM shop_order WHERE id=1").Scan(&balance, &entries); err != nil {
		t.Fatal(err)
	}
	if balance != 1000 || entries != 0 {
		t.Fatalf("after failed refund: refundable=%d ledger=%d", balance, entries)
	}
	if body, err := os.ReadFile(receipts); len(body) != 0 || err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected receipt: %q (%v)", body, err)
	}
}
