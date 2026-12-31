package orderqueue

import (
	"context"
	"github.com/hyperf/hf/interop/orderstore"
	"github.com/redis/go-redis/v9"
	"os"
	"testing"
	"time"
)

// Run only on fresh loopback services provisioned by CI, after bridge init.
func TestLiveDuplicateDelivery(t *testing.T) {
	if os.Getenv("M4_LIVE") != "1" {
		t.Skip("requires an isolated MySQL/Redis lab")
	}
	db, closeDB, err := orderstore.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	r, closeRedis, err := orderstore.Cache()
	if err != nil {
		t.Fatal(err)
	}
	defer closeRedis()
	q := Queue{DB: db, R: r}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	const event = "order:7123456:1"
	if _, err = db.ExecContext(ctx, "INSERT INTO m4_outbox(event_id,order_id,tenant,version,amount,note) VALUES(?,7123456,'demo',1,12.3400,NULL)", event); err != nil {
		t.Fatal(err)
	}
	checkpoint := func(string) {}
	if got, err := q.Relay(ctx, event, false, checkpoint); err != nil || got != "published" {
		t.Fatal(got, err)
	}
	raw, err := q.Reserve(ctx, 15)
	if err != nil {
		t.Fatal(err)
	}
	v, err := Decode(raw)
	if err != nil || v.Amount != "12.3400" {
		t.Fatal(v, err)
	}
	// Simulate loss of the ACK by applying the SQL transaction, then expiring its lease.
	if got, err := q.Apply(ctx, v, checkpoint); err != nil || got != "applied" {
		t.Fatal(got, err)
	}
	if err = r.ZAddArgs(ctx, Reserved, redis.ZAddArgs{XX: true, Members: []redis.Z{{Score: 1, Member: raw}}}).Err(); err != nil {
		t.Fatal(err)
	}
	if moved, err := q.Tick(ctx); err != nil || moved["reserved"] != 1 {
		t.Fatal(moved, err)
	}
	if n, err := q.Reload(ctx, "timeout"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if got, err := q.Consume(ctx, false, checkpoint); err != nil || got != "duplicate" {
		t.Fatal(got, err)
	}
	if got, err := q.Consume(ctx, false, checkpoint); err != nil || got != "empty" {
		t.Fatal(got, err)
	}
	var count, effects int
	if err = db.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM m4_inbox WHERE event_id=?), effects FROM m4_projection WHERE order_id=7123456", event).Scan(&count, &effects); err != nil || count != 1 || effects != 1 {
		t.Fatal(count, effects, err)
	}
}
