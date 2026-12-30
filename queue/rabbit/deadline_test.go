package rabbit

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/queue"
	amqp "github.com/rabbitmq/amqp091-go"
)

// Hold exactly one AMQP method on a real broker connection. New connections
// pass normally so an explicit next publication can prove recovery.
type stall struct {
	class, method byte
	write         bool
	seen, resume  chan struct{}
}

type brokerProxy struct {
	url              string
	active, accepted atomic.Int32
	next             atomic.Pointer[stall]
	cancel           context.CancelFunc
	wg               sync.WaitGroup
}

func newBrokerProxy(t *testing.T) *brokerProxy {
	t.Helper()
	url := livePublisherURL(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	p := &brokerProxy{url: strings.Replace(url, "127.0.0.1:15672", l.Addr().String(), 1), cancel: cancel}
	context.AfterFunc(ctx, func() { _ = l.Close() })
	p.wg.Go(func() {
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			p.accepted.Add(1)
			p.active.Add(1)
			p.wg.Go(func() {
				defer p.active.Add(-1)
				defer client.Close()
				broker, err := (&net.Dialer{}).DialContext(ctx, "tcp", "127.0.0.1:15672")
				if err != nil {
					return
				}
				defer broker.Close()
				p.relay(ctx, client, broker)
			})
		}
	})
	t.Cleanup(func() { cancel(); p.wg.Wait() })
	return p
}

func (p *brokerProxy) block(class, method byte, write bool) *stall {
	s := &stall{class, method, write, make(chan struct{}), make(chan struct{})}
	p.next.Store(s)
	return s
}

func (p *brokerProxy) relay(ctx context.Context, client, broker net.Conn) {
	stop := context.AfterFunc(ctx, func() { _ = client.Close(); _ = broker.Close() })
	defer stop()
	done := make(chan struct{})
	var pause atomic.Pointer[stall]
	go func() {
		defer close(done)
		defer broker.Close()
		var buf [16384]byte
		for {
			n, err := client.Read(buf[:])
			if err != nil {
				return
			}
			if s := pause.Load(); s != nil {
				close(s.seen)
				select {
				case <-s.resume:
				case <-ctx.Done():
				}
				return
			}
			if _, err := broker.Write(buf[:n]); err != nil {
				return
			}
		}
	}()
	defer func() { _ = client.Close(); <-done }()
	var h [7]byte
	for {
		if _, err := io.ReadFull(broker, h[:]); err != nil {
			return
		}
		n := binary.BigEndian.Uint32(h[3:])
		if n > 1<<20 {
			return
		}
		body := make([]byte, n+1)
		if _, err := io.ReadFull(broker, body); err != nil {
			return
		}
		if s := p.next.Load(); s != nil && h[0] == 1 && n >= 4 && body[1] == s.class && body[3] == s.method && p.next.CompareAndSwap(s, nil) {
			if !s.write {
				close(s.seen)
				select {
				case <-done:
				case <-ctx.Done():
				case <-s.resume:
				}
				return
			}
			// Deliver confirm.select-ok, then stop draining the client socket.
			pause.Store(s)
		}
		if _, err := client.Write(append(h[:], body...)); err != nil {
			return
		}
	}
}

func (p *brokerProxy) expectActive(t *testing.T, n int32) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for p.active.Load() != n && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if p.active.Load() != n {
		t.Fatalf("active connections=%d, want %d", p.active.Load(), n)
	}
}

func TestLivePublishBudget(t *testing.T) {
	const budget = 100 * time.Millisecond
	name := "deadline." + rand.Text()
	for _, tc := range []struct {
		name          string
		class, method byte
	}{
		{"handshake", 10, 10},
		{"channel", 20, 11},
		{"confirm-select", 85, 11},
		{"write", 85, 11},
		{"confirm", 60, 80},
		{"channel-close", 20, 41},
		{"connection-close", 10, 51},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for round := 1; round <= 3; round++ {
				proxy := newBrokerProxy(t)
				cfg := Config{URL: proxy.url, Queue: name}
				d, err := New(cfg)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = d.Close() })
				m, _ := queue.NewMessage("target", "audit", 1)
				var raw *Publisher
				var data []byte
				switch tc.name {
				case "connection-close", "write":
					raw, err = NewPublisherWithOptions(t.Context(), PublisherConfig{URL: proxy.url, Confirm: true}, PublisherOptions{CloseTimeout: budget})
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = raw.Close() })
					if tc.name == "write" {
						data = make([]byte, 8<<20)
					}
				case "handshake": // cold publish
				default:
					warm, _ := queue.NewMessage("warm", "audit", 1)
					if err := d.Publish(t.Context(), warm); err != nil {
						t.Fatal(err)
					}
				}
				s := proxy.block(tc.class, tc.method, tc.name == "write")
				watch := time.AfterFunc(2*time.Second, proxy.cancel)
				ctx, cancel := context.WithTimeout(t.Context(), budget)
				begin := time.Now()
				switch tc.name {
				case "connection-close":
					err = raw.Close()
				case "write":
					err = raw.Publish(ctx, cfg.Queue, amqp.Publishing{Body: data})
				default:
					err = d.Publish(ctx, m)
				}
				elapsed := time.Since(begin)
				watch.Stop()
				cancel()
				if s.write {
					close(s.resume)
				}
				select {
				case <-s.seen:
				default:
					t.Fatalf("round=%d interceptor not reached", round)
				}
				unknown := errors.Is(err, queue.ErrPublishUnknown)
				t.Logf("round=%d elapsed=%v deadline=%t unknown=%t success=%t", round, elapsed, errors.Is(err, context.DeadlineExceeded), unknown, err == nil)
				if elapsed > 500*time.Millisecond || unknown != (tc.name == "confirm" || tc.name == "write") {
					t.Fatal("unexpected budget or completion status")
				}
				switch tc.name {
				case "connection-close":
					if err == nil {
						t.Fatal("missing close error")
					}
				case "channel-close":
					if err != nil {
						t.Fatal("lost positive confirmation", err)
					}
				default:
					if !errors.Is(err, context.DeadlineExceeded) {
						t.Fatal("missing publication deadline", err)
					}
				}
				proxy.expectActive(t, 1) // only the original consumer
				next, _ := queue.NewMessage("next", "audit", 2)
				if err := d.Publish(t.Context(), next); err != nil {
					t.Fatal(err)
				}
				proxy.expectActive(t, 2)
				if err := d.Close(); err != nil {
					t.Fatal(err)
				}
				proxy.expectActive(t, 0)
			}
		})
	}
}

func TestLiveCancelPublishWithConsumer(t *testing.T) {
	proxy := newBrokerProxy(t)
	base := runtime.NumGoroutine()
	d, err := New(Config{URL: proxy.url, Queue: "cancel." + rand.Text()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	consumed := make(chan string, 16)
	consumer := make(chan error, 1)
	go func() {
		consumer <- d.Consume(ctx, func(_ context.Context, m queue.Message) error { consumed <- m.ID; return nil })
	}()
	received := func(want string) {
		t.Helper()
		select {
		case id := <-consumed:
			if id != want {
				t.Fatalf("got %s, want %s", id, want)
			}
		case err := <-consumer:
			t.Fatal("consumer disconnected", err)
		case <-ctx.Done():
			t.Fatal("expected delivery", want)
		}
	}
	control := func(id string) {
		t.Helper()
		m, _ := queue.NewMessage(id, "audit", 1)
		if err := d.Publish(ctx, m); err != nil {
			t.Fatal(err)
		}
		received(id)
	}
	control("start")
	for i := range 3 {
		m, _ := queue.NewMessage(fmt.Sprintf("lost-%d", i), "audit", 1)
		s := proxy.block(60, 80, false)
		active, cancel := context.WithCancel(ctx)
		result := make(chan error, 1)
		go func() { result <- d.Publish(active, m) }()
		select {
		case <-s.seen:
		case <-ctx.Done():
			cancel()
			t.Fatal("no ACK")
		}
		watch := time.AfterFunc(2*time.Second, proxy.cancel)
		wait, finish := context.WithTimeout(ctx, 100*time.Millisecond)
		started := time.Now()
		err := d.Publish(wait, m)
		elapsed := time.Since(started)
		finish()
		cancel()
		watch.Stop()
		t.Logf("round=%d waiting=%v", i+1, elapsed)
		if elapsed > 500*time.Millisecond || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, queue.ErrPublishUnknown) {
			t.Fatal("waiting sender affected in-flight call", err)
		}
		select {
		case err := <-result:
			if !errors.Is(err, context.Canceled) || !errors.Is(err, queue.ErrPublishUnknown) {
				t.Fatal("lost ambiguous result", err)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("cancellation stalled")
		}
		proxy.expectActive(t, 1)
		received(m.ID)
		control(fmt.Sprintf("next-%d", i))
		proxy.expectActive(t, 2)
	}
	stop()
	if err := <-consumer; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	proxy.expectActive(t, 0)
	for until := time.Now().Add(2 * time.Second); runtime.NumGoroutine() > base && time.Now().Before(until); {
		time.Sleep(time.Millisecond)
	}
	t.Logf("accepted=%d active=%d goroutines before=%d after=%d", proxy.accepted.Load(), proxy.active.Load(), base, runtime.NumGoroutine())
	if proxy.accepted.Load() != 5 || runtime.NumGoroutine() > base {
		t.Fatal("unexpected reconnects or goroutines")
	}
}

func TestLiveCloseDuringPublish(t *testing.T) {
	proxy := newBrokerProxy(t)
	m, _ := queue.NewMessage("close", "audit", 1)
	name := "shutdown." + rand.Text()
	for i := range 3 {
		d, err := New(Config{URL: proxy.url, Queue: name})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		handle := *d
		ack := proxy.block(60, 80, false)
		result := make(chan error, 1)
		go func() { result <- d.Publish(t.Context(), m) }()
		select {
		case <-ack.seen:
		case <-time.After(2 * time.Second):
			t.Fatal("no ACK")
		}
		watch := time.AfterFunc(2*time.Second, proxy.cancel)
		start := time.Now()
		err = handle.Close()
		elapsed := time.Since(start)
		watch.Stop()
		t.Logf("round=%d close=%v", i+1, elapsed)
		if err != nil || elapsed > 500*time.Millisecond {
			t.Fatal("driver close did not interrupt publish", err)
		}
		if err := <-result; !errors.Is(err, queue.ErrClosed) || !errors.Is(err, queue.ErrPublishUnknown) {
			t.Fatal("lost in-flight outcome", err)
		}
		if handle != *d || d.Close() != nil || !errors.Is(d.Publish(t.Context(), m), queue.ErrClosed) {
			t.Fatal("copied handle must share shutdown with the original")
		}
		proxy.expectActive(t, 0)
	}
}

func TestLiveRejectedExchange(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p, err := NewPublisher(ctx, PublisherConfig{URL: livePublisherURL(t), Exchange: "missing." + rand.Text(), Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	err = p.Publish(ctx, "audit", amqp.Publishing{})
	var rejected *amqp.Error
	if !errors.As(err, &rejected) || rejected.Code != amqp.NotFound || errors.Is(err, queue.ErrPublishUnknown) {
		t.Fatal("missing broker rejection", err)
	}
}
