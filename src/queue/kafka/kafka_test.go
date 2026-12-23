package kafka

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/queue"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
)

func TestConfigAndCRC32(t *testing.T) {
	for _, cfg := range []Config{{Topic: "jobs"}, {Brokers: []string{"localhost:9092"}}, {Topic: "jobs", Brokers: []string{""}}} {
		if d, err := New(cfg); err == nil {
			d.Close()
			t.Fatal("accepted invalid config")
		}
	}
	// Observed PHP partition assignments in the four-partition M4 probe.
	for key, want := range map[string]int{"9007199254740993": 3, "9007199254740994": 0, "9007199254740995": 2} {
		if got := partition([]byte(key), 4); got != want {
			t.Fatalf("%s: %d", key, got)
		}
	}
	d, err := New(Config{Brokers: []string{"127.0.0.1:19092"}, Topic: "jobs", Key: func(queue.Message) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Consume(t.Context(), func(context.Context, queue.Message) error { return nil }); err == nil {
		t.Fatal("missing group accepted")
	}
	if err := d.Publish(t.Context(), queue.Message{}); !errors.Is(err, queue.ErrInvalid) {
		t.Fatal(err)
	}
	m, _ := queue.NewMessage("id", "test", nil)
	if err := d.Publish(t.Context(), m); err == nil {
		t.Fatal("empty routing key accepted")
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := d.Publish(t.Context(), m); !errors.Is(err, queue.ErrClosed) {
		t.Fatal(err)
	}
}

func TestLiveOffsetRecovery(t *testing.T) {
	if os.Getenv("M4B_BROKER") != "kafka" || os.Getenv("KAFKA_TEST_LOG") == "" {
		t.Skip("run scripts/m4b-rabbit-kafka.sh")
	}
	log, err := os.ReadFile(os.Getenv("KAFKA_TEST_LOG"))
	if err != nil || !bytes.Contains(log, []byte("Kafka version: 3.9.1")) {
		t.Fatal("expected a fresh Apache Kafka 3.9.1 lab", err)
	}
	t.Log("broker=Kafka version=3.9.1")
	ctx, stop := context.WithTimeout(t.Context(), 35*time.Second)
	defer stop()
	const address = "127.0.0.1:19092"
	const key = "9007199254740993"
	cfg := Config{Brokers: []string{address}, Topic: "m4b.orders", Group: "m4b.project", Key: func(queue.Message) string { return key }}
	client, err := kgo.NewClient(kgo.SeedBrokers(address), kgo.RecordPartitioner(kgo.ManualPartitioner()))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	admin := kadm.NewClient(client)
	topic, err := admin.CreateTopic(ctx, 4, 1, nil, cfg.Topic)
	if err != nil || topic.Err != nil {
		t.Fatal(err, topic.Err)
	}
	check := func(want int64) {
		t.Helper()
		offsets, err := admin.FetchOffsets(ctx, cfg.Group)
		if err != nil {
			t.Fatal(err)
		}
		o, ok := offsets.Lookup(cfg.Topic, 3)
		if !ok || o.Err != nil || o.At != want {
			t.Fatalf("want partition 3 at %d, got %+v", want, offsets)
		}
		t.Logf("group=%s partition=3 committed=%d", cfg.Group, o.At)
	}
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, id := range []string{"v1", "v2"} {
		m, err := queue.NewMessage(id, "order.changed", map[string]string{"order_id": key})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Publish(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	crash := errors.New("inbox unavailable")
	var ids []string
	err = d.Consume(ctx, func(c context.Context, m queue.Message) error {
		ids = append(ids, m.ID)
		if string(m.Payload) != `{"order_id":"9007199254740993"}` || m.Name != "order.changed" {
			return errors.New("wire mismatch")
		}
		if m.ID == "v2" {
			return crash
		}
		return nil
	})
	if !errors.Is(err, crash) || !slices.Equal(ids, []string{"v1", "v2"}) {
		t.Fatal(err, ids)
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
	check(2)
	t.Logf("handler calls=%v", ids)
	bad := &kgo.Record{Topic: cfg.Topic, Partition: 3, Value: []byte("invalid")}
	if err := client.ProduceSync(ctx, bad).FirstErr(); err != nil {
		t.Fatal(err)
	}
	err = d.Consume(ctx, func(context.Context, queue.Message) error { return errors.New("accepted malformed JSON") })
	if !errors.Is(err, queue.ErrInvalid) {
		t.Fatal(err)
	}
	check(2)
	t.Log("malformed record retained")
}
