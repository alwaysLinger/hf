package tasks

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/queue"
	"github.com/redis/go-redis/v9"
)

func TestM16TasksValidation(t *testing.T) {
	client := redis.NewClient(&redis.Options{})
	defer client.Close()
	if _, err := New(nil, "test", nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil Redis client: %v", err)
	}
	for _, prefix := range []string{"", "bad|prefix", "prefix*", strings.Repeat("a", 95)} {
		if _, err := New(client, prefix, nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("prefix %q: %v", prefix, err)
		}
	}
	tasks, err := New(client, "dev:example-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, id := range []string{"", "_leading", "no spaces", "bad|id", "tick:invalid", strings.Repeat("a", 65)} {
		if _, err := tasks.Result(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Errorf("result ID %q: %v", id, err)
		}
	}
	if err := tasks.Publish(ctx, "tick:123", "scheduled"); !errors.Is(err, ErrInvalid) {
		t.Errorf("reserved ID: %v", err)
	}
	for _, value := range []string{"", string([]byte{255}), strings.Repeat("é", 2049)} {
		if err := tasks.Publish(ctx, "A_1-a.z", value); !errors.Is(err, ErrInvalid) {
			t.Errorf("value of %d bytes: %v", len(value), err)
		}
	}
	if !validValue(strings.Repeat("é", 2048)) || !validID(strings.Repeat("a", 64)) {
		t.Fatal("rejected valid boundary")
	}
}

func TestM16TasksInvalidDelivery(t *testing.T) {
	valid := queue.Message{Name: jobName, ID: "A_1-a.z", Payload: []byte(`"订单"`)}
	if v, err := decode(valid); err != nil || v != "订单" {
		t.Fatalf("valid delivery: %q %v", v, err)
	}
	for _, m := range []queue.Message{
		{Name: "unknown", ID: "1", Payload: valid.Payload},
		{Name: jobName, ID: "bad|id", Payload: valid.Payload},
		{Name: jobName, ID: "1", Payload: []byte("null")},
		{Name: jobName, ID: "1", Payload: []byte("123")},
	} {
		if _, err := decode(m); !errors.Is(err, queue.ErrPermanent) || !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid delivery %+v: %v", m, err)
		}
	}
}

func TestM16TasksRulesAndCancellation(t *testing.T) {
	c := redis.NewClient(&redis.Options{})
	defer c.Close()
	s, err := New(c, "cron", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, once := range []bool{false, true} {
		if err := s.Schedule(ctx, "63 * * * * *", once); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid rule, once=%v: %v", once, err)
		}
		if err := s.Schedule(ctx, "*/3 * * * * *", once); !errors.Is(err, context.Canceled) {
			t.Errorf("cancel schedule, once=%v: %v", once, err)
		}
	}
	if id := slotID(time.Unix(123456, 0)); id != "tick:123456" || !validID(id) {
		t.Errorf("tick ID %q", id)
	}
}
