package nats

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/queue"
	js "github.com/nats-io/nats.go"
)

func TestRequireExactSubject(t *testing.T) {
	if _, err := New(Config{URL: "nats://127.0.0.1:1", Subject: "orders.*", Stream: "ORDERS", Durable: "reader"}); err == nil {
		t.Fatal("accepted wildcard subject")
	}
}

func TestLiveJetStream(t *testing.T) {
	addr := os.Getenv("M4B_TEST_NATS")
	if addr == "" {
		t.Skip("start disposable brokers with scripts/m4b-nats-nsq.sh")
	}
	id := "M4B_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	cfg := Config{URL: addr, Subject: id + ".created", Stream: id, Durable: "worker"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	conn, err := js.Connect(addr)
	must(err)
	defer conn.Close()
	stream, err := conn.JetStream()
	must(err)
	_, err = stream.AddStream(&js.StreamConfig{Name: cfg.Stream, Subjects: []string{cfg.Subject}, Storage: js.FileStorage})
	must(err)
	defer stream.DeleteStream(cfg.Stream)
	_, err = stream.AddConsumer(cfg.Stream, &js.ConsumerConfig{Durable: cfg.Durable, FilterSubject: cfg.Subject, AckPolicy: js.AckExplicitPolicy, AckWait: 10 * time.Second})
	must(err)
	mismatch := cfg
	mismatch.Subject = "orders.other"
	if stray, err := New(mismatch); err == nil {
		stray.Close()
		t.Fatal("accepted wrong subject")
	}
	d, err := New(cfg)
	must(err)
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	msg := queue.Message{ID: "order-1", Generation: 2, Name: "save", Payload: []byte(`{"amount":"19.2000","city":"深圳"}`)}
	if err := d.Publish(ctx, queue.Message{}); !errors.Is(err, queue.ErrInvalid) {
		t.Fatalf("invalid publish: %v", err)
	}
	must(d.Publish(ctx, msg))
	sentinel := errors.New("store unavailable")
	calls := 0
	err = d.Consume(ctx, func(ctx context.Context, m queue.Message) error {
		calls++
		if m.Generation != msg.Generation || m.ID != msg.ID || m.Name != msg.Name || string(m.Payload) != string(msg.Payload) {
			t.Fatal(m)
		}
		state, err := stream.ConsumerInfo(cfg.Stream, cfg.Durable)
		must(err)
		if state.NumAckPending != 1 || state.AckFloor.Stream != 0 {
			t.Fatal("acknowledged before handler returned")
		}
		if d.Consume(ctx, func(context.Context, queue.Message) error { return nil }) == nil {
			t.Fatal("parallel Consume accepted")
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) || calls != 1 {
		t.Fatalf("delivery count %d, got %v", calls, err)
	}
	must(d.Close())
	next, err := New(cfg)
	must(err)
	defer next.Close()
	retry, stop := context.WithCancel(ctx)
	defer stop()
	var ids []string
	err = next.Consume(retry, func(ctx context.Context, m queue.Message) error {
		ids = append(ids, m.ID)
		if len(ids) == 1 {
			state, err := stream.ConsumerInfo(cfg.Stream, cfg.Durable)
			must(err)
			if state.Delivered.Consumer != 2 || state.Delivered.Stream != 1 {
				t.Fatal("expected redelivery", state.Delivered)
			}
			msg.ID = "order-2"
			return next.Publish(ctx, msg)
		}
		stop()
		return nil
	})
	if !errors.Is(err, context.Canceled) || len(ids) != 2 || ids[0] != "order-1" || ids[1] != "order-2" {
		t.Fatalf("%v, %v", ids, err)
	}
	state, err := stream.ConsumerInfo(cfg.Stream, cfg.Durable)
	must(err)
	if state.NumAckPending != 0 || state.NumPending != 0 || state.AckFloor.Stream != 2 {
		t.Fatal(state)
	}
	// Let a complete empty fetch expire before cancelling the next one.
	idle, done := context.WithCancel(ctx)
	defer done()
	timer := time.AfterFunc(1200*time.Millisecond, done)
	defer timer.Stop()
	err = next.Consume(idle, func(context.Context, queue.Message) error { return errors.New("unexpected delivery") })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("idle cancellation: %v", err)
	}
	if err := next.Publish(idle, msg); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	must(next.Close())
	must(next.Close())
	if !errors.Is(next.Publish(ctx, msg), queue.ErrClosed) {
		t.Fatal("post-close publish")
	}
	t.Logf("live jetstream: delivered=%d ack_floor=%d pending=%d retry=%s idle_cancel=true", state.Delivered.Consumer, state.AckFloor.Stream, state.NumAckPending, ids[0])
}
