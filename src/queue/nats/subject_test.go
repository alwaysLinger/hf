package nats

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/queue"
	js "github.com/nats-io/nats.go"
)

func TestSubjectFilters(t *testing.T) {
	for _, tc := range []struct {
		filter, subject string
		want            bool
	}{
		{"a.*", "a.b", true},
		{"a.*", "a.b.c", false},
		{"a.>", "a.b.c", true},
		{"a.>", "a", false},
		{"a.>.b", "a.c.b", false},
		{"a.>", "a..c", false},
		{"a.*", "a.*", false},
		{"a.>", "a.bad name", false},
		{"a.b*", "a.bc", false},
		{"a", "a", true},
		{"", "", false},
	} {
		if matches(tc.filter, tc.subject) != tc.want {
			t.Fatal(tc)
		}
	}
}

func TestLiveWildcardGroup(t *testing.T) {
	if os.Getenv("M30_LIVE") != "1" {
		t.Skip("requires disposable JetStream")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	id := "ORDERS_" + rand.Text()
	filter := id + ".*"
	group := "billing"
	cfg := Config{URL: os.Getenv("M4B_TEST_NATS"), Stream: id, Durable: "workers", Subject: id + ".created"}
	conn, err := js.Connect(cfg.URL)
	check(err)
	defer conn.Close()
	stream, err := conn.JetStream()
	check(err)
	_, err = stream.AddStream(&js.StreamConfig{Name: id, Subjects: []string{id + ".>"}, Storage: js.FileStorage})
	check(err)
	defer stream.DeleteStream(id)
	_, err = stream.AddConsumer(id, &js.ConsumerConfig{
		Durable: cfg.Durable, FilterSubject: filter, DeliverSubject: "deliver." + id,
		DeliverGroup: group, AckPolicy: js.AckExplicitPolicy, AckWait: 10 * time.Second,
	})
	check(err)
	if bad, err := NewFiltered(cfg, filter, "other"); err == nil {
		bad.Close()
		t.Fatal("accepted another queue group")
	}
	a, err := NewFiltered(cfg, filter, group)
	check(err)
	defer a.Close()
	b, err := NewFiltered(cfg, filter, group)
	check(err)
	defer b.Close()
	var mu sync.Mutex
	seen := make(map[string]int)
	var counts [2]int
	start := func(d *Driver, index int) (context.CancelFunc, <-chan error) {
		run, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		before := d.conn.NumSubscriptions()
		go func() {
			done <- d.Consume(run, func(_ context.Context, m queue.Message) error {
				mu.Lock()
				defer mu.Unlock()
				counts[index]++
				seen[m.ID]++
				return nil
			})
		}()
		for d.conn.NumSubscriptions() <= before {
			select {
			case err := <-done:
				stop()
				t.Fatal(err)
			case <-ctx.Done():
				stop()
				t.Fatal(ctx.Err())
			case <-time.After(10 * time.Millisecond):
			}
		}
		check(d.conn.Flush())
		return stop, done
	}
	stopA, doneA := start(a, 0)
	defer stopA()
	stopB, doneB := start(b, 1)
	defer stopB()
	wait := func(n uint64) {
		t.Helper()
		for {
			check(ctx.Err())
			state, err := stream.ConsumerInfo(id, cfg.Durable)
			check(err)
			if state.AckFloor.Consumer == n && state.NumAckPending == 0 && state.NumPending == 0 {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	m, _ := queue.NewMessage("ignored", "event", 1)
	if err := a.PublishTo(ctx, id+".outside.path", m); err == nil {
		t.Fatal("published beyond filter")
	}
	raw, _ := queue.Encode(m)
	_, err = stream.Publish(id+".outside.path", raw)
	check(err)
	for i := range 64 {
		m.ID = rand.Text()
		if i%2 == 0 {
			check(a.Publish(ctx, m))
		} else {
			check(a.PublishTo(ctx, id+".paid", m))
		}
	}
	wait(64)
	stopA()
	if err := <-doneA; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	check(a.conn.Flush())
	m.ID = "after-stop"
	check(b.Publish(ctx, m))
	wait(65)
	stopB()
	if err := <-doneB; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(seen) != 65 || seen["ignored"] != 0 || seen["after-stop"] != 1 || counts[0] == 0 || counts[1] < 2 || counts[0]+counts[1] != 65 {
		t.Fatal(len(seen), counts)
	}
	t.Logf("group deliveries=%v unique=%d outside=0 pending=0", counts, len(seen))
}
