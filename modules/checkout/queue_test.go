package checkout

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/redis/go-redis/v9"
)

func TestOrderQueueReusesClients(t *testing.T) {
	db, cache := new(sql.DB), new(redis.Client)
	q := OrderQueue(db, cache)
	if q.DB != db || q.R != cache {
		t.Fatal("expected the application's SQL and Redis clients")
	}
}

func TestQueueArguments(t *testing.T) {
	for _, id := range []string{"order:1:1", "order:9007199254740993:2", "order:18446744073709551615:2147483647"} {
		if !validEventID(id) {
			t.Errorf("rejected %q", id)
		}
	}
	// Invalid arguments must fail before attempting any database or queue operation.
	for _, args := range [][]string{
		nil, {"order:1:1", "repair"}, {""}, {"1"}, {"order:1"}, {"user:1:1"},
		{"order:0:1"}, {"order:01:1"}, {"order:18446744073709551616:1"},
		{"order:1:0"}, {"order:1:-1"}, {"order:1:01"}, {"order:1:2147483648"},
		{"order:1:1:1"}, {"order:1:1 "}, {"order:1:1\n"},
	} {
		if out, err := Relay(context.Background(), args, nil); out != "" || err == nil {
			t.Errorf("relay accepted %q", args)
		}
	}
	if out, err := Consume(context.Background(), []string{"order:1:1"}, nil); out != "" || err == nil {
		t.Fatal("consume should take no arguments")
	}
}

func TestQueueResult(t *testing.T) {
	for _, tc := range []struct{ id, status, want string }{
		{"order:9007199254740993:1", "published", `{"event_id":"order:9007199254740993:1","status":"published"}`},
		{"order:5:1", "already_published", `{"event_id":"order:5:1","status":"already_published"}`},
		{"", "applied", `{"status":"applied"}`},
		{"", "duplicate", `{"status":"duplicate"}`},
		{"", "empty", `{"status":"empty"}`},
	} {
		if got, err := queueResult(tc.id, tc.status, nil); err != nil || got != tc.want {
			t.Errorf("got %q, %v, want %q", got, err, tc.want)
		}
	}
	// A failed commit/ACK must not emit a successful status.
	if got, err := queueResult("order:5:1", "published", context.DeadlineExceeded); got != "" || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("failure hidden: %q %v", got, err)
	}
}
