package rabbit

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hyperf/hf/queue"
	amqp "github.com/rabbitmq/amqp091-go"
)

func TestPublisherOptions(t *testing.T) {
	for _, tc := range []struct {
		cfg  PublisherConfig
		opts PublisherOptions
	}{
		{PublisherConfig{}, PublisherOptions{DeclareDurableTopic: true}},
		{PublisherConfig{}, PublisherOptions{CloseTimeout: -1}},
		{PublisherConfig{Confirm: true}, PublisherOptions{ReuseChannel: true}},
		{PublisherConfig{Mandatory: true}, PublisherOptions{ReuseChannel: true}},
		{PublisherConfig{Confirm: true, Mandatory: true}, PublisherOptions{ReuseChannel: true}},
	} {
		tc.cfg.URL = "amqp://127.0.0.1:1"
		p, err := NewPublisherWithOptions(t.Context(), tc.cfg, tc.opts)
		var dial *net.OpError
		if err == nil || p != nil || errors.As(err, &dial) {
			t.Fatalf("invalid options must fail before dialing: %+v %v", tc, err)
		}
	}
}

func TestLivePublisherOptions(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cfg := PublisherConfig{URL: livePublisherURL(t), Exchange: "events." + rand.Text(), Mandatory: true, Confirm: true}
	observer, err := amqp.Dial(cfg.URL)
	check(err)
	defer observer.Close()
	ch, err := observer.Channel()
	check(err)
	defer ch.Close()
	opts := PublisherOptions{DeclareDurableTopic: true}
	first, err := NewPublisherWithOptions(ctx, cfg, opts)
	check(err)
	defer first.Close()
	defer ch.ExchangeDelete(cfg.Exchange, false, false)
	check(ch.ExchangeDeclarePassive(cfg.Exchange, "topic", true, false, false, false, nil))
	check(ch.ExchangeDeclare(cfg.Exchange, "topic", true, false, false, false, nil))
	if err := first.Publish(ctx, "events.none", amqp.Publishing{}); !errors.Is(err, ErrUnroutable) {
		t.Fatal(err)
	}
	q, err := ch.QueueDeclare("", false, true, true, false, nil)
	check(err)
	check(ch.QueueBind(q.Name, "events.*", cfg.Exchange, false, nil))
	check(first.Publish(ctx, "events.first", amqp.Publishing{Body: []byte("first")}))
	check(first.Close())
	msg, ok, err := ch.Get(q.Name, true)
	check(err)
	if !ok || string(msg.Body) != "first" {
		t.Fatal("missing confirmed message")
	}

	// Redeclare the same topic while opting into a single unconfirmed channel.
	cfg.Confirm, cfg.Mandatory = false, false
	opts.ReuseChannel = true
	p, err := NewPublisherWithOptions(ctx, cfg, opts)
	check(err)
	defer p.Close()
	shared := p.shared
	if shared == nil {
		t.Fatal("no reusable channel")
	}
	var wg sync.WaitGroup
	const count = 40
	for i := range count {
		wg.Go(func() {
			key := "events." + strconv.Itoa(i)
			if err := p.Publish(ctx, key, amqp.Publishing{Body: []byte(key)}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if p.shared != shared || shared.IsClosed() {
		t.Fatal("channel was replaced")
	}
	check(p.Close())
	check(p.Close())
	waitForMessages(t, ch, q.Name, count)
	seen := make(map[string]bool)
	for range count {
		row, ok, err := ch.Get(q.Name, true)
		check(err)
		if !ok || seen[row.RoutingKey] || string(row.Body) != row.RoutingKey {
			t.Fatalf("missing, duplicate or mixed message: %+v", row)
		}
		seen[row.RoutingKey] = true
	}
	if _, ok, err := ch.Get(q.Name, true); ok || err != nil {
		t.Fatal("unexpected extra delivery", err)
	}

	conflict := cfg
	conflict.Exchange += ".conflict"
	check(ch.ExchangeDeclare(conflict.Exchange, "direct", true, false, false, false, nil))
	defer ch.ExchangeDelete(conflict.Exchange, false, false)
	bad, err := NewPublisherWithOptions(ctx, conflict, opts)
	var protocolErr *amqp.Error
	if bad != nil || !errors.As(err, &protocolErr) || protocolErr.Code != amqp.PreconditionFailed || !strings.Contains(err.Error(), "declare") {
		t.Fatal("expected explicit declaration conflict", err)
	}

	// A missing exchange closes the shared channel asynchronously. Even after
	// the exchange is created, a failed publisher must not retry or reopen.
	missing := cfg
	missing.Exchange += ".missing"
	broken, err := NewPublisherWithOptions(ctx, missing, PublisherOptions{ReuseChannel: true})
	check(err)
	defer broken.Close()
	closed := broken.shared.NotifyClose(make(chan *amqp.Error, 1))
	_ = broken.Publish(ctx, "events.lost", amqp.Publishing{})
	select {
	case cause := <-closed:
		if cause == nil || cause.Code != amqp.NotFound {
			t.Fatal("missing channel error", cause)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	check(ch.ExchangeDeclare(missing.Exchange, "topic", false, false, false, false, nil))
	defer ch.ExchangeDelete(missing.Exchange, false, false)
	check(ch.QueueBind(q.Name, "events.*", missing.Exchange, false, nil))
	if err := broken.Publish(ctx, "events.again", amqp.Publishing{}); !errors.Is(err, queue.ErrClosed) {
		t.Fatal("reused failed channel", err)
	}
	if err := broken.Close(); !errors.As(err, &protocolErr) || protocolErr.Code != amqp.NotFound {
		t.Fatal("lost async broker error", err)
	}
	if _, ok, err := ch.Get(q.Name, true); ok || err != nil {
		t.Fatal("unexpected resend", err)
	}

	for _, tc := range []struct {
		reuse         bool
		class, method byte
	}{
		{false, 10, 51}, // connection.close-ok
		{true, 10, 51},
		{true, 20, 41}, // channel.close-ok
	} {
		opts := PublisherOptions{ReuseChannel: tc.reuse, CloseTimeout: 100 * time.Millisecond}
		idle, seen := dropPublisherReply(t, ctx, cfg, opts, tc.class, tc.method)
		start := time.Now()
		err := idle.Close()
		if err == nil || time.Since(start) > 2*time.Second {
			t.Fatal("close did not respect the configured budget", err)
		}
		select {
		case <-seen:
		default:
			t.Fatal("missing close handshake")
		}
		if idle.Close() != err {
			t.Fatal("inconsistent close error")
		}
	}
}

// Unconfirmed writes can still be enqueued by RabbitMQ after the connection
// closes. A separate observer checks the entire batch became visible.
func waitForMessages(t testing.TB, ch *amqp.Channel, name string, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		q, err := ch.QueueInspect(name)
		if err != nil {
			t.Fatal(err)
		}
		if q.Messages == want {
			return
		}
		if q.Messages > want || time.Now().After(deadline) {
			t.Fatalf("expected %d messages, got %d", want, q.Messages)
		}
		time.Sleep(time.Millisecond)
	}
}

func BenchmarkLivePublisherChannel(b *testing.B) {
	cfg := PublisherConfig{URL: livePublisherURL(b), Exchange: "benchmark." + rand.Text()}
	observer, err := amqp.Dial(cfg.URL)
	if err != nil {
		b.Fatal(err)
	}
	defer observer.Close()
	ch, err := observer.Channel()
	if err != nil {
		b.Fatal(err)
	}
	defer ch.Close()
	if err := ch.ExchangeDeclare(cfg.Exchange, "topic", true, false, false, false, nil); err != nil {
		b.Fatal(err)
	}
	defer ch.ExchangeDelete(cfg.Exchange, false, false)
	msg := amqp.Publishing{Body: bytes.Repeat([]byte{'x'}, 256), ContentType: "text/plain", DeliveryMode: amqp.Persistent}
	for _, name := range []string{"fresh", "reuse"} {
		b.Run(name, func(b *testing.B) {
			check := func(err error) {
				b.Helper()
				if err != nil {
					b.Fatal(err)
				}
			}
			q, err := ch.QueueDeclare("", false, true, true, false, nil)
			check(err)
			defer ch.QueueDelete(q.Name, false, false, false)
			check(ch.QueueBind(q.Name, "events.*", cfg.Exchange, false, nil))
			p, err := NewPublisherWithOptions(b.Context(), cfg, PublisherOptions{ReuseChannel: name == "reuse"})
			check(err)
			defer p.Close()
			times := make([]time.Duration, b.N)
			b.ResetTimer()
			batch := time.Now()
			for i := range b.N {
				start := time.Now()
				err := p.Publish(b.Context(), "events.web", msg)
				times[i] = time.Since(start)
				if err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
			check(p.Close())
			waitForMessages(b, ch, q.Name, b.N)
			b.ReportMetric(float64(b.N)/time.Since(batch).Seconds(), "ready-msg/s")
			slices.Sort(times)
			b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "calls/s")
			b.ReportMetric(float64(times[(b.N-1)/2].Nanoseconds()), "p50-ns")
			b.ReportMetric(float64(times[(b.N-1)*95/100].Nanoseconds()), "p95-ns")
		})
	}
}
