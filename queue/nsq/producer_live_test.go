package nsq

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/hyperf/hf/queue"
	client "github.com/nsqio/go-nsq"
)

// Consume a real nsqd confirmation on the wire, then withhold it from the
// publisher. Only the connection under test sees the simulated loss.
type lostConfirmation struct {
	net.Conn
	cancel context.CancelFunc
}

func (c lostConfirmation) Read(b []byte) (int, error) {
	kind, data, err := client.ReadUnpackedResponse(c.Conn)
	if err != nil {
		return 0, err
	}
	if kind != client.FrameTypeResponse || string(data) != "OK" {
		return 0, errors.New("expected PUB confirmation")
	}
	c.cancel()
	return c.Conn.Read(b)
}

func TestLiveNSQPublishInterruption(t *testing.T) {
	addr := os.Getenv("M4B_TEST_NSQ")
	if addr == "" {
		t.Skip("start a disposable nsqd with .github/checks/messaging/nats-nsq.sh")
	}
	cfg := Config{Address: addr, Topic: "interrupt_" + rand.Text(), Channel: "worker"}
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	publish := func(ctx context.Context, id string) error {
		msg, _ := queue.NewMessage(id, "save", "ok")
		return d.Publish(ctx, msg)
	}
	if err := publish(ctx, "before"); err != nil {
		t.Fatal(err)
	}
	received := make(chan string, 4)
	done := make(chan error, 1)
	go func() {
		done <- d.Consume(ctx, func(ctx context.Context, m queue.Message) error {
			select {
			case received <- m.ID:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	wait := func(want string) {
		t.Helper()
		select {
		case got := <-received:
			if got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
		case err := <-done:
			t.Fatal("consumer stopped", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	wait("before")
	url := "http://" + os.Getenv("M4B_TEST_NSQ_HTTP") + "/stats?format=json&topic=" + cfg.Topic + "&channel=" + cfg.Channel
	subscriber := func() string {
		t.Helper()
		state := channelStats(t, url)
		if len(state.Clients) != 1 || state.Clients[0].Address == "" {
			t.Fatal("expected one consumer", state)
		}
		return state.Clients[0].Address
	}
	consumer := subscriber()
	interrupted, cancel := context.WithCancel(ctx)
	defer cancel()
	socket := <-d.producer.slot
	first := socket.LocalAddr().String()
	d.producer.slot <- lostConfirmation{socket, cancel}
	err = publish(interrupted, "unconfirmed")
	if !errors.Is(err, context.Canceled) || !errors.Is(err, queue.ErrPublishUnknown) {
		t.Fatal(err)
	}
	wait("unconfirmed")
	if err := publish(ctx, "after"); err != nil {
		t.Fatal(err)
	}
	wait("after")
	next := <-d.producer.slot
	d.producer.slot <- next
	if next == nil || next.LocalAddr().String() == first || subscriber() != consumer {
		t.Fatal("expected a new publisher and the same subscription")
	}
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	state := channelStats(t, url)
	if state.Messages != 3 || state.Active != 0 || state.Depth != 0 || state.Requeued != 0 || len(received) != 0 {
		t.Fatal(state)
	}
	t.Logf("publisher connections=2 subscriber connections=1, lost confirmation after nsqd OK, messages=%d requeues=%d depth=%d in_flight=%d", state.Messages, state.Requeued, state.Depth, state.Active)
}
