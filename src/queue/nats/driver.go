// Package nats implements queue.Driver using an existing JetStream pull consumer.
package nats

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/huangdijia/hyperf-go/src/queue"
	js "github.com/nats-io/nats.go"
)

// Config identifies one durable subscription. Provision the stream and consumer
// separately, with explicit acknowledgments and a single, exact filter subject.
type Config struct {
	URL, Stream, Subject, Durable string
	Options                       []js.Option
}

type Driver struct {
	cfg    Config
	conn   *js.Conn
	stream js.JetStreamContext
	active atomic.Bool
}

var _ queue.Driver = (*Driver)(nil)

// New owns the connection. Closing a driver never deletes its durable consumer.
func New(cfg Config) (*Driver, error) {
	if cfg.URL == "" || cfg.Stream == "" || cfg.Durable == "" || cfg.Subject == "" || strings.ContainsAny(cfg.Subject, "*>\t\r\n ") {
		return nil, errors.New("nats: URL, stream, exact subject and durable required")
	}
	c, err := js.Connect(cfg.URL, cfg.Options...)
	if err != nil {
		return nil, err
	}
	stream, err := c.JetStream()
	if err != nil {
		c.Close()
		return nil, err
	}
	info, err := stream.ConsumerInfo(cfg.Stream, cfg.Durable)
	if err != nil {
		c.Close()
		return nil, err
	}
	cc := info.Config
	if cc.Durable != cfg.Durable || cc.DeliverSubject != "" || cc.AckPolicy != js.AckExplicitPolicy ||
		cc.FilterSubject != cfg.Subject || cc.MaxDeliver == 1 {
		c.Close()
		return nil, errors.New("nats: require a matching durable pull consumer with explicit ACK and redelivery")
	}
	return &Driver{cfg: cfg, conn: c, stream: stream}, nil
}

// Publish waits for PubAck. Do not suppress intentional retries sharing a job ID.
func (d *Driver) Publish(ctx context.Context, m queue.Message) error {
	if d.conn.IsClosed() {
		return queue.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := queue.Encode(m)
	if err != nil {
		return err
	}
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err = d.stream.Publish(d.cfg.Subject, data, js.Context(wait), js.ExpectStream(d.cfg.Stream))
	return err
}

// Consume pulls one message at a time and finishes in-flight ACKs even when a
// successful handler cancels ctx. An error leaves recovery to the next consumer.
func (d *Driver) Consume(ctx context.Context, handler queue.Handler) error {
	if d.conn.IsClosed() {
		return queue.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if handler == nil {
		return errors.New("nats: handler required")
	}
	if !d.active.CompareAndSwap(false, true) {
		return errors.New("nats: consumer already active")
	}
	defer d.active.Store(false)
	s, err := d.stream.PullSubscribe(d.cfg.Subject, d.cfg.Durable, js.Bind(d.cfg.Stream, d.cfg.Durable), js.AckExplicit(), js.Context(ctx))
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, js.ErrBadSubscription) {
			return ctx.Err()
		}
		return err
	}
	defer s.Unsubscribe()
	for ctx.Err() == nil {
		poll, cancel := context.WithTimeout(ctx, time.Second)
		batch, err := s.Fetch(1, js.Context(poll))
		cancel()
		// The subscription context may unsubscribe before Fetch sees cancellation.
		// Preserve unrelated broker errors and never drop a fetched message.
		if ctx.Err() != nil && errors.Is(err, js.ErrBadSubscription) {
			return ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, js.ErrTimeout) {
			continue
		}
		if err != nil {
			return err
		}
		msg := batch[0]
		job, err := queue.Decode(msg.Data)
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			err = handler(ctx, job)
		}
		if err != nil {
			if nack := msg.Nak(js.AckWait(2 * time.Second)); nack != nil {
				return errors.Join(err, nack)
			}
			return err
		}
		if err := msg.AckSync(js.AckWait(2 * time.Second)); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (d *Driver) Close() error {
	d.conn.Close()
	return nil
}
