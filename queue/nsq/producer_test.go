package nsq

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/hyperf/hf/queue"
	client "github.com/nsqio/go-nsq"
)

const publishBudget = 100 * time.Millisecond
const publishLimit = 500 * time.Millisecond
const hardStop = 2 * time.Second

func localPublisher(t *testing.T) (*Driver, *net.TCPListener) {
	t.Helper()
	ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	d, err := New(Config{Address: ln.Addr().String(), Topic: "jobs", Channel: "worker"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d, ln
}

type sample struct {
	err     error
	elapsed time.Duration
}

func startPublish(ctx context.Context, d *Driver, m queue.Message, budget time.Duration) <-chan sample {
	done := make(chan sample, 1)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, budget)
		defer cancel()
		start := time.Now()
		err := d.Publish(ctx, m)
		done <- sample{err, time.Since(start)}
	}()
	return done
}

func checkPublish(t *testing.T, done <-chan sample, want error, unknown bool) error {
	t.Helper()
	select {
	case got := <-done:
		t.Logf("Publish elapsed=%s unknown=%t err=%v", got.elapsed, errors.Is(got.err, queue.ErrPublishUnknown), got.err)
		if got.elapsed > publishLimit || !errors.Is(got.err, want) || errors.Is(got.err, queue.ErrPublishUnknown) != unknown {
			t.Fatalf("publish exceeded budget or wrong result: %+v", got)
		}
		return got.err
	case <-time.After(hardStop):
		t.Fatal("publish did not return")
		return nil
	}
}

type peer struct {
	*net.TCPConn
	reader *bufio.Reader
}

func acceptPublisher(t *testing.T, ln *net.TCPListener) *peer {
	t.Helper()
	limit := time.Now().Add(hardStop)
	ln.SetDeadline(limit)
	c, err := ln.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	// A blocked operation may never issue another read on the peer.
	// Force the peer closed at two seconds even in that case.
	timer := time.AfterFunc(time.Until(limit), func() { c.Close() })
	t.Cleanup(func() { timer.Stop(); c.Close() })
	c.SetDeadline(limit)
	p := &peer{c, bufio.NewReader(c)}
	p.command(t, "  V2IDENTIFY\n")
	return p
}

func (p *peer) command(t *testing.T, line string) {
	t.Helper()
	if text, err := p.reader.ReadString('\n'); text != line || err != nil {
		t.Fatalf("expected %q, got %q %v", line, text, err)
	}
	if _, err := client.ReadResponse(p.reader); err != nil {
		t.Fatal(err)
	}
}

func (p *peer) ok(t *testing.T) {
	t.Helper()
	if _, err := p.Write([]byte{0, 0, 0, 6, 0, 0, 0, 0, 'O', 'K'}); err != nil {
		t.Fatal(err)
	}
}

func (p *peer) closed(t *testing.T) {
	t.Helper()
	if _, err := p.reader.ReadByte(); err != io.EOF {
		t.Fatal("expected EOF without another command", err)
	}
	p.Close()
}

func checkClose(t *testing.T, d *Driver) {
	t.Helper()
	start := time.Now()
	err := d.Close()
	elapsed := time.Since(start)
	if err != nil || elapsed > publishLimit {
		t.Fatalf("Close elapsed=%s err=%v", elapsed, err)
	}
	t.Logf("Close elapsed=%s", elapsed)
}

func TestPublishBudget(t *testing.T) {
	msg, _ := queue.NewMessage("1", "save", "ok")
	for _, stage := range []string{"normal", "identify", "close-identify", "confirm", "close", "enqueue"} {
		t.Run(stage, func(t *testing.T) {
			d, ln := localPublisher(t)
			budget := publishBudget
			if stage == "enqueue" {
				budget = hardStop
			}
			done := startPublish(t.Context(), d, msg, budget)
			p := acceptPublisher(t, ln)
			if stage == "identify" || stage == "close-identify" {
				want := context.DeadlineExceeded
				if stage == "close-identify" {
					checkClose(t, d)
					want = queue.ErrClosed
				}
				checkPublish(t, done, want, false)
				p.closed(t)
				return
			}
			p.ok(t)
			p.command(t, "PUB jobs\n")
			switch stage {
			case "normal":
				p.ok(t)
				checkPublish(t, done, nil, false)
			case "enqueue":
				// A waiting caller must not interrupt the publish that owns the socket.
				waiting := startPublish(t.Context(), d, msg, publishBudget)
				short := startPublish(t.Context(), d, msg, 25*time.Millisecond)
				checkPublish(t, short, context.DeadlineExceeded, false)
				checkPublish(t, waiting, context.DeadlineExceeded, false)
				p.ok(t)
				checkPublish(t, done, nil, false)
			case "confirm":
				checkPublish(t, done, context.DeadlineExceeded, true)
			case "close":
				checkClose(t, d)
				checkPublish(t, done, queue.ErrClosed, true)
			}
			if err := d.Close(); err != nil {
				t.Fatal(err)
			}
			p.closed(t)
		})
	}
}

func TestPublishCancelReconnect(t *testing.T) {
	before := runtime.NumGoroutine()
	d, ln := localPublisher(t)
	msg, _ := queue.NewMessage("1", "save", "ok")
	canceled, stop := context.WithCancel(t.Context())
	stop()
	checkPublish(t, startPublish(canceled, d, msg, publishBudget), context.Canceled, false)
	for range 8 {
		ctx, cancel := context.WithCancelCause(t.Context())
		done := startPublish(ctx, d, msg, hardStop)
		p := acceptPublisher(t, ln)
		p.ok(t)
		p.command(t, "PUB jobs\n")
		cause := errors.New("worker stopped")
		cancel(cause)
		if err := checkPublish(t, done, context.Canceled, true); !errors.Is(err, cause) {
			t.Fatal("lost cancellation cause", err)
		}
		p.closed(t)
	}
	done := startPublish(t.Context(), d, msg, publishBudget)
	p := acceptPublisher(t, ln)
	p.ok(t)
	p.command(t, "PUB jobs\n")
	p.ok(t)
	checkPublish(t, done, nil, false)
	d.Close()
	p.closed(t)
	if err := d.Publish(t.Context(), msg); err != queue.ErrClosed {
		t.Fatal(err)
	}
	deadline := time.Now().Add(hardStop)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Fatalf("goroutines grew from %d to %d", before, after)
	}
	t.Logf("connections closed=9 goroutines before=%d after=%d", before, runtime.NumGoroutine())
}

func TestPublishReplies(t *testing.T) {
	msg, _ := queue.NewMessage("1", "save", "ok")
	for _, reply := range []string{"rejected", "malformed", "lost"} {
		t.Run(reply, func(t *testing.T) {
			d, ln := localPublisher(t)
			done := startPublish(t.Context(), d, msg, publishBudget)
			p := acceptPublisher(t, ln)
			p.ok(t)
			p.command(t, "PUB jobs\n")
			switch reply {
			case "rejected":
				if _, err := p.Write([]byte{0, 0, 0, 6, 0, 0, 0, 1, 'N', 'O'}); err != nil {
					t.Fatal(err)
				}
				checkPublish(t, done, client.ErrProtocol{Reason: "NO"}, false)
			case "malformed":
				if _, err := p.Write([]byte{0x7f, 0xff, 0xff, 0xff}); err != nil {
					t.Fatal(err)
				}
				checkPublish(t, done, queue.ErrPublishUnknown, true)
			case "lost":
				p.Close()
				checkPublish(t, done, io.EOF, true)
			}
		})
	}
}

// Model a socket poller timeout delivered before the context timer runs.
func TestPublishSocketDeadline(t *testing.T) {
	expired := time.Now().Add(-time.Second)
	for _, op := range []string{"dial", "write", "read"} {
		timeout := &net.OpError{Op: op, Net: "tcp", Err: os.ErrDeadlineExceeded}
		err := deadlineError(timeout, expired, expired.Add(time.Second))
		if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, timeout) || !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal(op, err)
		}
		if err := deadlineError(timeout, expired, expired.Add(-time.Second)); err != timeout {
			t.Fatal("transport limit mistaken for caller deadline", err)
		}
	}
	if err := deadlineError(io.EOF, expired, expired); err != io.EOF {
		t.Fatal(err)
	}
}
