package orders

import (
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestPaymentReplay(t *testing.T) {
	db := testDB(t)
	start := make(chan struct{})
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			req := httptest.NewRequestWithContext(t.Context(), "POST", "/payment", strings.NewReader(`{"id":"p1","amount":200}`))
			req.Header.Set("Content-Type", "application/json")
			<-start
			res, err := Payment(req, db)
			if err != nil || res.Status != 200 {
				t.Errorf("payment: status=%d err=%v", res.Status, err)
			}
		})
	}
	close(start)
	group.Wait()
	var paid, entries int
	if err := db.QueryRow("SELECT paid, (SELECT COUNT(*) FROM shop_ledger WHERE kind='payment' AND event_id='p1' AND amount=200) FROM shop_order WHERE id=1").Scan(&paid, &entries); err != nil {
		t.Fatal(err)
	}
	if paid != 200 || entries != 1 {
		t.Fatalf("after 16 copies: paid=%d ledger=%d", paid, entries)
	}
}
