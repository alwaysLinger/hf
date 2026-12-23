package rabbit

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/queue"
	amqp "github.com/rabbitmq/amqp091-go"
)

func TestInvalidConfig(t *testing.T) {
	for _, cfg := range []Config{{}, {Queue: "test"}, {Queue: "test", URL: "amqp://u:secret@host:badport/"}, {Queue: strings.Repeat("a", 256), URL: "amqp://localhost"}} {
		d, err := New(cfg)
		if err == nil {
			d.Close()
			t.Fatal("accepted invalid config")
		}
		if strings.Contains(err.Error(), "secret") {
			t.Fatal("URL credentials exposed")
		}
	}
}

func TestLiveMandatoryAndRecovery(t *testing.T) {
	pw := os.Getenv("M4_RABBIT_PASSWORD")
	if os.Getenv("M4B_BROKER") != "rabbit" || len(pw) != 36 {
		t.Skip("run scripts/m4b-rabbit-kafka.sh")
	}
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	cfg := Config{URL: "amqp://hf4:" + pw + "@127.0.0.1:15672/", Queue: "m4b.orders"}
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	t.Logf("broker=%s version=%s", d.conn.Properties["product"], d.conn.Properties["version"])
	observer, err := d.conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	check := func(want int) {
		t.Helper()
		state, err := observer.QueueInspect(cfg.Queue)
		if err != nil || state.Messages != want || state.Consumers != 0 {
			t.Fatal(state, err)
		}
		t.Logf("ready=%d consumers=%d", state.Messages, state.Consumers)
	}
	v1, _ := queue.NewMessage("v1", "order.changed", "9007199254740993")
	v2, _ := queue.NewMessage("v2", "order.changed", "9007199254740993")
	missing := cfg
	missing.RoutingKey = "m4b.missing"
	other, err := New(missing)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := other.Publish(ctx, v1); !errors.Is(err, ErrUnroutable) {
		t.Fatal(err)
	} else {
		t.Log(err)
	}
	check(0)
	if err := d.Publish(ctx, queue.Message{}); !errors.Is(err, queue.ErrInvalid) {
		t.Fatal(err)
	}
	for _, m := range []queue.Message{v1, v2} {
		if err := d.Publish(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	check(2)
	var ids []string
	crash := errors.New("inbox unavailable")
	err = d.Consume(ctx, func(c context.Context, m queue.Message) error {
		ids = append(ids, m.ID)
		if string(m.Payload) != `"9007199254740993"` || m.Name != "order.changed" {
			return errors.New("wire mismatch")
		}
		if m.ID == "v2" {
			return crash
		}
		return nil
	})
	if !errors.Is(err, crash) || !slices.Equal(ids, []string{"v1", "v2"}) {
		t.Fatal(ids, err)
	}
	check(1)
	retry, cancel := context.WithCancel(ctx)
	defer cancel()
	err = d.Consume(retry, func(c context.Context, m queue.Message) error {
		ids = append(ids, m.ID)
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || !slices.Equal(ids, []string{"v1", "v2", "v2"}) {
		t.Fatal(err, ids)
	}
	check(0)
	t.Logf("handler calls=%v", ids)
	if err := observer.PublishWithContext(ctx, "", cfg.Queue, true, false, amqp.Publishing{Body: []byte("invalid")}); err != nil {
		t.Fatal(err)
	}
	err = d.Consume(ctx, func(context.Context, queue.Message) error { return errors.New("accepted malformed JSON") })
	if !errors.Is(err, queue.ErrInvalid) {
		t.Fatal(err)
	}
	check(1)
	t.Log("malformed record requeued")
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := d.Publish(ctx, v1); !errors.Is(err, queue.ErrClosed) {
		t.Fatal(err)
	}
}
