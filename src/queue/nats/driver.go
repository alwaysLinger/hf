// Package nats implements queue.Driver using an existing JetStream consumer.
package nats

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/hyperf/hyperf-go/src/queue"
	js "github.com/nats-io/nats.go"
)

// Config identifies one durable subscription. Provision the stream and consumer
// separately, with explicit acknowledgments. Subject is the default publish target.
type Config struct {
	URL, Stream, Subject, Durable string
	Options                       []js.Option
}

type Driver struct {
	filter string
	group  string
	cfg    Config
	conn   *js.Conn
	stream js.JetStreamContext
	active atomic.Bool
}

var _ queue.Driver = (*Driver)(nil)

// New owns the connection. Closing a driver never deletes its durable consumer.
func New(cfg Config) (*Driver, error) {
	return NewFiltered(cfg, cfg.Subject, "")
}

// NewFiltered binds a single filter to an existing durable. An empty group
// selects pull delivery. A named group requires a matching push consumer.
func NewFiltered(cfg Config, filter, group string) (*Driver, error) {
	if cfg.URL == "" || cfg.Stream == "" || cfg.Durable == "" || !matches(filter, cfg.Subject) || strings.ContainsAny(group, "*> \t\r\n\x00") {
		return nil, errors.New("nats: invalid subscription or publish subject")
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
	if cc.Durable != cfg.Durable || (cc.DeliverSubject == "") != (group == "") || cc.DeliverGroup != group || cc.AckPolicy != js.AckExplicitPolicy ||
		cc.FilterSubject != filter || len(cc.FilterSubjects) != 0 || cc.MaxDeliver == 1 {
		c.Close()
		return nil, errors.New("nats: require a matching durable consumer with explicit ACK and redelivery")
	}
	return &Driver{cfg: cfg, conn: c, stream: stream, filter: filter, group: group}, nil
}

// Publish waits for PubAck. Do not suppress intentional retries sharing a job ID.
func (d *Driver) Publish(ctx context.Context, m queue.Message) error {
	return d.PublishTo(ctx, d.cfg.Subject, m)
}

// PublishTo requires a concrete subject covered by this driver's filter.
func (d *Driver) PublishTo(ctx context.Context, subject string, m queue.Message) error {
	if !matches(d.filter, subject) {
		return errors.New("nats: publish subject outside subscription")
	}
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
	_, err = d.stream.Publish(subject, data, js.Context(wait), js.ExpectStream(d.cfg.Stream))
	return err
}

// Consume handles one message at a time and finishes in-flight ACKs even when a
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
	var s *js.Subscription
	var err error
	bind := js.Bind(d.cfg.Stream, d.cfg.Durable)
	if d.group == "" {
		s, err = d.stream.PullSubscribe(d.filter, d.cfg.Durable, bind, js.AckExplicit(), js.Context(ctx))
	} else {
		s, err = d.stream.QueueSubscribeSync(d.filter, d.group, bind, js.AckExplicit(), js.ManualAck())
	}
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, js.ErrBadSubscription) {
			return ctx.Err()
		}
		return err
	}
	defer s.Unsubscribe()
	for ctx.Err() == nil {
		poll, cancel := context.WithTimeout(ctx, time.Second)
		var msg *js.Msg
		if d.group == "" {
			var batch []*js.Msg
			batch, err = s.Fetch(1, js.Context(poll))
			if err == nil && len(batch) > 0 {
				msg = batch[0]
			}
		} else {
			msg, err = s.NextMsgWithContext(poll)
		}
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
		if msg == nil {
			continue
		}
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
