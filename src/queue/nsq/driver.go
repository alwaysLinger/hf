// Package nsq implements queue.Driver with direct or lookupd-based subscription.
package nsq

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hyperf/hyperf-go/src/queue"
	client "github.com/nsqio/go-nsq"
)

// Config requires a persistent topic and channel. Create the channel before a
// publisher starts if other channels already subscribe to this topic.
type Config struct {
	Address, Topic, Channel string
}

type Driver struct {
	lookup   []string
	interval time.Duration
	cfg      Config
	producer *client.Producer
	active   atomic.Bool
	closed   chan struct{}
	once     sync.Once
}

var _ queue.Driver = (*Driver)(nil)

func settings() *client.Config {
	cfg := client.NewConfig()
	cfg.MaxInFlight = 1
	// go-nsq sends FIN itself above a positive MaxAttempts. The application
	// must explicitly decide when to quarantine a delivery.
	cfg.MaxAttempts = 0
	cfg.OutputBufferTimeout = 25 * time.Millisecond
	cfg.HeartbeatInterval = 2 * time.Second
	cfg.ReadTimeout = 6 * time.Second
	return cfg
}

// New creates a producer. The first Publish opens its connection.
func New(cfg Config) (*Driver, error) {
	host, port, err := net.SplitHostPort(cfg.Address)
	if err != nil || host == "" || port == "" ||
		!client.IsValidTopicName(cfg.Topic) || !client.IsValidChannelName(cfg.Channel) ||
		strings.HasSuffix(cfg.Channel, "#ephemeral") || strings.HasSuffix(cfg.Topic, "#ephemeral") {
		return nil, errors.New("nsq: TCP address, persistent topic and channel required")
	}
	p, err := client.NewProducer(cfg.Address, settings())
	if err != nil {
		return nil, err
	}
	return &Driver{cfg: cfg, producer: p, closed: make(chan struct{})}, nil
}

// Publish waits for nsqd's response. Cancellation after submitting a command
// leaves the outcome uncertain and requires idempotent processing.
func (d *Driver) Publish(ctx context.Context, m queue.Message) error {
	select {
	case <-d.closed:
		return queue.ErrClosed
	default:
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := queue.Encode(m)
	if err != nil {
		return err
	}
	done := make(chan *client.ProducerTransaction, 1)
	if err = d.producer.PublishAsync(d.cfg.Topic, data, done); err != nil {
		return err
	}
	select {
	case result := <-done:
		return result.Error
	case <-ctx.Done():
		return ctx.Err()
	case <-d.closed:
		return queue.ErrClosed
	}
}

// Consume owns the subscription until it returns. The business handler runs on
// the caller goroutine, never on go-nsq's background dispatcher.
func (d *Driver) Consume(ctx context.Context, handler queue.Handler) error {
	select {
	case <-d.closed:
		return queue.ErrClosed
	default:
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if handler == nil {
		return errors.New("nsq: handler required")
	}
	if !d.active.CompareAndSwap(false, true) {
		return errors.New("nsq: consumer already active")
	}
	defer d.active.Store(false)
	cfg := settings()
	if len(d.lookup) > 0 {
		cfg.LookupdPollInterval = d.interval
		cfg.LookupdPollTimeout = 2 * time.Second
		cfg.LowRdyIdleTimeout = time.Second
		cfg.LowRdyTimeout = 2 * time.Second
		cfg.RDYRedistributeInterval = 250 * time.Millisecond
	}
	c, err := client.NewConsumer(d.cfg.Topic, d.cfg.Channel, cfg)
	if err != nil {
		return err
	}
	inbox := make(chan *client.Message)
	done := make(chan struct{})
	c.AddHandler(client.HandlerFunc(func(m *client.Message) error {
		m.DisableAutoResponse()
		select {
		case inbox <- m:
		case <-done:
			m.RequeueWithoutBackoff(0)
		}
		return nil
	}))
	defer func() {
		close(done)
		c.Stop()
		<-c.StopChan
	}()
	if len(d.lookup) > 0 {
		err = c.ConnectToNSQLookupds(d.lookup)
	} else {
		err = c.ConnectToNSQD(d.cfg.Address)
	}
	if err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-d.closed:
			return queue.ErrClosed
		case <-c.StopChan:
			return errors.New("nsq: consumer stopped")
		case msg := <-inbox:
			if err := deliver(ctx, msg, handler); err != nil {
				return err
			}
		}
	}
}

func deliver(ctx context.Context, msg *client.Message, handler queue.Handler) error {
	// A handler panic unwinds on the caller goroutine and also releases the job.
	defer func() {
		if !msg.HasResponded() {
			msg.RequeueWithoutBackoff(0)
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	job, err := queue.Decode(msg.Body)
	if err != nil {
		return err
	}
	if err = handler(ctx, job); err != nil {
		return err
	}
	msg.Finish()
	return nil
}

// Close is idempotent. Cancel Consume's context and wait for it first.
func (d *Driver) Close() error {
	d.once.Do(func() { close(d.closed); d.producer.Stop() })
	return nil
}
