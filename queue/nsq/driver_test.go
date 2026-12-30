package nsq

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/hyperf/hf/queue"
)

func TestPersistentNames(t *testing.T) {
	if _, err := New(Config{Address: "127.0.0.1:1", Topic: "orders", Channel: "reader#ephemeral"}); err == nil {
		t.Fatal("ephemeral channel")
	}
	if cfg := settings(); cfg.MaxAttempts != 0 || cfg.MaxInFlight != 1 {
		t.Fatal("must not auto-finish repeatedly failed messages")
	}
}

type counts struct {
	Depth    int `json:"depth"`
	Active   int `json:"in_flight_count"`
	Requeued int `json:"requeue_count"`
	Messages int `json:"message_count"`
	Clients  []struct {
		Address string `json:"remote_address"`
	} `json:"clients"`
}

func channelStats(t *testing.T, url string) counts {
	t.Helper()
	c := http.Client{Timeout: time.Second}
	res, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var data struct{ Topics []struct{ Channels []counts } }
	if err = json.NewDecoder(res.Body).Decode(&data); err != nil {
		t.Fatal(err)
	}
	if len(data.Topics) != 1 || len(data.Topics[0].Channels) != 1 {
		t.Fatal("missing topic/channel")
	}
	return data.Topics[0].Channels[0]
}

func TestLiveNSQ(t *testing.T) {
	addr := os.Getenv("M4B_TEST_NSQ")
	if addr == "" {
		t.Skip("start disposable brokers with .github/checks/messaging/nats-nsq.sh")
	}
	cfg := Config{Address: addr, Topic: "m4b_" + strconv.FormatInt(time.Now().UnixNano(), 10), Channel: "worker"}
	url := "http://" + os.Getenv("M4B_TEST_NSQ_HTTP") + "/stats?format=json&topic=" + cfg.Topic + "&channel=" + cfg.Channel
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	d, err := New(cfg)
	must(err)
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	msg := queue.Message{ID: "order-1", Name: "save", Payload: []byte(`{"amount":"19.2000","city":"深圳"}`)}
	if err := d.Publish(ctx, queue.Message{}); !errors.Is(err, queue.ErrInvalid) {
		t.Fatalf("invalid publish: %v", err)
	}
	must(d.Publish(ctx, msg))
	sentinel := errors.New("store unavailable")
	calls := 0
	err = d.Consume(ctx, func(ctx context.Context, m queue.Message) error {
		calls++
		if m.ID != msg.ID || m.Name != msg.Name || string(m.Payload) != string(msg.Payload) {
			t.Fatal(m)
		}
		if state := channelStats(t, url); state.Active != 1 {
			t.Fatal("early FIN", state)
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
			msg.ID = "order-2"
			return next.Publish(ctx, msg)
		}
		stop()
		return nil
	})
	if !errors.Is(err, context.Canceled) || len(ids) != 2 || ids[0] != "order-1" || ids[1] != "order-2" {
		t.Fatalf("%v, %v", ids, err)
	}
	idle, done := context.WithCancel(ctx)
	defer done()
	timer := time.AfterFunc(250*time.Millisecond, done)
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
	state := channelStats(t, url)
	if state.Requeued < 1 || state.Depth != 0 || state.Active != 0 || state.Messages != 2 {
		t.Fatal(state)
	}
	t.Logf("live nsqd: messages=%d requeues=%d in_flight=%d depth=%d retry=%s idle_cancel=true", state.Messages, state.Requeued, state.Active, state.Depth, ids[0])
}
