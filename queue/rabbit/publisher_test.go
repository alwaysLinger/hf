package rabbit

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/queue"
	amqp "github.com/rabbitmq/amqp091-go"
)

func TestPublisherInputs(t *testing.T) {
	for _, cfg := range []PublisherConfig{
		{},
		{URL: "amqp://user:secret@localhost:bad/"},
		{URL: "amqp://localhost", Exchange: strings.Repeat("x", 256)},
		{URL: "amqp://localhost", Mandatory: true},
	} {
		p, err := NewPublisher(t.Context(), cfg)
		if err == nil {
			p.Close()
			t.Fatal("invalid config accepted")
		}
		var dialErr *net.OpError
		if strings.Contains(err.Error(), "secret") || errors.As(err, &dialErr) {
			t.Fatal("invalid config must be rejected locally without leaking credentials")
		}
	}
	long := strings.Repeat("x", 256)
	if validatePublishing(long, amqp.Publishing{}) == nil ||
		validatePublishing("", amqp.Publishing{ContentType: long}) == nil ||
		validatePublishing("", amqp.Publishing{Headers: amqp.Table{long: "value"}}) == nil {
		t.Fatal("accepted an oversized AMQP short string")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := NewPublisher(ctx, PublisherConfig{URL: "amqp://localhost"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestPublisherNestedHeaders(t *testing.T) {
	validate := func(value any) error {
		return validatePublishing("key", amqp.Publishing{Headers: amqp.Table{"items": []any{value}}})
	}
	name := strings.Repeat("界", 85) // 255 UTF-8 bytes
	if err := validate(amqp.Table{name: []any{math.MinInt32, math.MaxInt32, int64(math.MinInt64), int64(math.MaxInt64)}}); err != nil {
		t.Fatal(err)
	}
	if validate(amqp.Table{name + "x": true}) == nil {
		t.Error("accepted an oversized nested header name")
	}
	if validate(amqp.Table{"bad": make(chan int)}) == nil {
		t.Error("skipped the AMQP field type validation")
	}
	if strconv.IntSize > 32 {
		for _, n := range []int64{math.MinInt32 - 1, math.MaxInt32 + 1} {
			if err := validate(amqp.Table{"n": int(n)}); err == nil || !strings.Contains(err.Error(), "int64") {
				t.Errorf("expected int64 guidance for %d, got %v", n, err)
			}
		}
	}
}

func TestPublisherHeaderDepth(t *testing.T) {
	headers := amqp.Table{"value": true}
	for range 32 {
		headers = amqp.Table{"items": []any{headers}}
	}
	if err := validatePublishing("", amqp.Publishing{Headers: headers}); err != nil {
		t.Fatal("64 nested containers must be accepted", err)
	}
	if validatePublishing("", amqp.Publishing{Headers: amqp.Table{"extra": headers}}) == nil {
		t.Fatal("accepted 65 nested containers")
	}
	cycle := amqp.Table{}
	cycle["loop"] = []any{cycle}
	if validatePublishing("", amqp.Publishing{Headers: cycle}) == nil {
		t.Fatal("accepted cyclic headers")
	}
}

func TestPublisherHandshakeCancellation(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		p, err := NewPublisher(ctx, PublisherConfig{URL: "amqp://" + ln.Addr().String()})
		if err == nil {
			p.Close()
		}
		done <- err
	}()
	deadline, _ := ctx.Deadline()
	ln.(*net.TCPListener).SetDeadline(deadline)
	sock, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()
	sock.SetDeadline(deadline)
	header := make([]byte, 8)
	if _, err := io.ReadFull(sock, header); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation did not interrupt the AMQP handshake")
	}
	if _, err := sock.Read(header); !errors.Is(err, io.EOF) {
		t.Fatal("connection left open", err)
	}
}

func livePublisherURL(t testing.TB) string {
	t.Helper()
	pw := os.Getenv("M4_RABBIT_PASSWORD")
	if os.Getenv("M4B_BROKER") != "rabbit" || len(pw) != 36 {
		t.Skip("requires disposable RabbitMQ")
	}
	return "amqp://hf4:" + pw + "@127.0.0.1:15672/"
}

func TestLivePublisher(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cfg := PublisherConfig{URL: livePublisherURL(t), Exchange: "events.topic." + rand.Text()}
	// Only the observer owns the topology.
	observer, err := amqp.Dial(cfg.URL)
	check(err)
	defer observer.Close()
	ch, err := observer.Channel()
	check(err)
	defer ch.Close()
	check(ch.ExchangeDeclare(cfg.Exchange, "topic", false, false, false, false, nil))
	defer ch.ExchangeDelete(cfg.Exchange, false, false)
	routes := []struct{ key, body, name string }{
		{"events.click.web", `{"source":"web","count":1}`, ""},
		{"events.click.app", `{"source":"app","count":1}`, ""},
	}
	for i, r := range routes {
		q, err := ch.QueueDeclare("", false, true, true, false, nil)
		check(err)
		routes[i].name = q.Name
		check(ch.QueueBind(q.Name, r.key, cfg.Exchange, false, nil))
	}
	for _, mode := range []struct{ mandatory, confirm bool }{{false, false}, {false, true}, {true, true}} {
		cfg.Mandatory, cfg.Confirm = mode.mandatory, mode.confirm
		p, err := NewPublisher(ctx, cfg)
		check(err)
		defer p.Close()
		conn := p.conn
		canceled, stop := context.WithCancel(ctx)
		stop()
		if err := p.Publish(canceled, routes[0].key, amqp.Publishing{}); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		err = p.Publish(ctx, "events.missing", amqp.Publishing{Body: []byte("missing")})
		if cfg.Mandatory {
			if !errors.Is(err, ErrUnroutable) {
				t.Fatal(err)
			}
		} else {
			check(err)
		}
		for _, r := range routes {
			check(p.Publish(ctx, r.key, amqp.Publishing{
				ContentType: "text/plain", DeliveryMode: amqp.Persistent, Body: []byte(r.body),
				CorrelationId: r.key, Headers: amqp.Table{"source": r.key},
			}))
		}
		if p.conn != conn || conn.IsClosed() {
			t.Fatal("publisher did not reuse its connection")
		}
		check(p.Close())
		check(p.Close())
		if err := p.Publish(ctx, "", amqp.Publishing{}); !errors.Is(err, queue.ErrClosed) {
			t.Fatal(err)
		}
		for _, r := range routes {
			msg, ok, err := ch.Get(r.name, true)
			check(err)
			if !ok || msg.Exchange != cfg.Exchange || msg.RoutingKey != r.key || !bytes.Equal(msg.Body, []byte(r.body)) ||
				msg.ContentType != "text/plain" || msg.DeliveryMode != amqp.Persistent || msg.CorrelationId != r.key || msg.Headers["source"] != r.key {
				t.Fatalf("delivery mismatch for %s: %+v", r.key, msg)
			}
			_, ok, err = ch.Get(r.name, true)
			check(err)
			if ok {
				t.Fatal("unexpected duplicate or cross-route delivery")
			}
		}
	}

	// Discard a real broker ACK after routing. Neither timeout nor Close
	// may retry the ambiguous message or let another caller inherit its ACK.
	cfg.Confirm = true
	for _, closeActive := range []bool{false, true} {
		p, acked := dropPublisherReply(t, ctx, cfg, PublisherOptions{}, 60, 80) // basic.ack
		active, stop := context.WithCancel(ctx)
		defer stop()
		done := make(chan error, 1)
		r := routes[0]
		body := []byte{0, 0xff, 0x7f}
		go func() { done <- p.Publish(active, r.key, amqp.Publishing{Body: body}) }()
		select {
		case <-acked:
		case <-ctx.Done():
			t.Fatal("missing broker ACK")
		}
		wait, finish := context.WithTimeout(ctx, 10*time.Millisecond)
		err = p.Publish(wait, r.key, amqp.Publishing{})
		finish()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("waiting caller", err)
		}
		want := context.Canceled
		if closeActive {
			check(p.Close())
			want = queue.ErrClosed
		} else {
			stop()
		}
		select {
		case err := <-done:
			if !errors.Is(err, want) {
				t.Fatal("in-flight caller", err)
			}
		case <-ctx.Done():
			t.Fatal("stalled publish not interrupted")
		}
		if err := p.Publish(ctx, r.key, amqp.Publishing{}); !errors.Is(err, queue.ErrClosed) {
			t.Fatal(err)
		}
		check(p.Close())
		msg, ok, err := ch.Get(r.name, true)
		check(err)
		if !ok || !bytes.Equal(msg.Body, body) || msg.MessageCount != 0 {
			t.Fatal("expected one binary publication despite lost ACK")
		}
	}
}

// Withhold a broker method and any subsequent replies, including EOF.
func dropPublisherReply(t *testing.T, ctx context.Context, cfg PublisherConfig, opts PublisherOptions, class, method byte) (*Publisher, <-chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	const address = "127.0.0.1:15672"
	broker, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = broker.Close() })
	seen := make(chan struct{})
	go func() {
		client, err := ln.Accept()
		if err != nil {
			return
		}
		defer client.Close()
		done := make(chan struct{})
		go func() { defer close(done); _, _ = io.Copy(broker, client); _ = broker.Close() }()
		var header [7]byte
		for {
			if _, err := io.ReadFull(broker, header[:]); err != nil {
				return
			}
			n := binary.BigEndian.Uint32(header[3:])
			if n > 1<<20 {
				return
			}
			frame := make([]byte, n+1) // includes frame end
			if _, err := io.ReadFull(broker, frame); err != nil {
				return
			}
			if header[0] == 1 && n >= 4 && bytes.Equal(frame[:4], []byte{0, class, 0, method}) {
				close(seen)
				select {
				case <-done:
				case <-ctx.Done():
				}
				return
			}
			if _, err := client.Write(append(header[:], frame...)); err != nil {
				return
			}
		}
	}()
	cfg.URL = strings.Replace(cfg.URL, address, ln.Addr().String(), 1)
	p, err := NewPublisherWithOptions(ctx, cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p, seen
}
