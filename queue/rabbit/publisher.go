package rabbit

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"sync"
	"time"

	"github.com/hyperf/hf/queue"
	amqp "github.com/rabbitmq/amqp091-go"
)

// PublisherConfig targets an existing exchange (empty for the default exchange).
type PublisherConfig struct {
	URL, Exchange string
	// Mandatory reports returned messages as ErrUnroutable. Requires Confirm.
	Mandatory bool
	// Confirm waits for the broker's publisher confirm. Without it, success
	// only reports a client write. Neither mode guarantees consumption.
	Confirm bool
}

// PublisherOptions configures optional publisher behavior. The zero value
// preserves NewPublisher's topology, channel and shutdown policies.
type PublisherOptions struct {
	// DeclareDurableTopic declares a named, durable, non-auto-delete topic
	// exchange before returning. An incompatible exchange fails startup.
	DeclareDurableTopic bool
	// ReuseChannel shares one channel across unconfirmed writes. Requires
	// both Confirm and Mandatory to be false. It never reconnects or retries.
	ReuseChannel bool
	// CloseTimeout bounds idle shutdown, including any shared channel.
	// Zero defaults to five seconds.
	CloseTimeout time.Duration
}

// Publisher owns one connection. Concurrent callers are serialized so that
// interrupting a blocked write never invalidates another in-flight message.
type Publisher struct {
	cfg           PublisherConfig
	conn          *amqp.Connection
	socket        net.Conn
	shared        *amqp.Channel
	channelErrors <-chan *amqp.Error
	closeTimeout  time.Duration
	busy          chan struct{}
	done          chan struct{}
	once          sync.Once
	closeErr      error
}

// NewPublisher connects without declaring exchanges, queues or bindings.
// ctx bounds connection setup, including the TLS and AMQP handshakes.
func NewPublisher(ctx context.Context, cfg PublisherConfig) (*Publisher, error) {
	return NewPublisherWithOptions(ctx, cfg, PublisherOptions{})
}

// NewPublisherWithOptions connects and optionally declares the exchange
// within ctx. It never declares queues or bindings.
func NewPublisherWithOptions(ctx context.Context, cfg PublisherConfig, opts PublisherOptions) (*Publisher, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(cfg.Exchange) > 255 {
		return nil, errors.New("rabbit: exchange exceeds 255 bytes")
	}
	if cfg.Mandatory && !cfg.Confirm {
		return nil, errors.New("rabbit: mandatory publishing requires confirmations")
	}
	if opts.DeclareDurableTopic && cfg.Exchange == "" {
		return nil, errors.New("rabbit: declaring a durable topic requires a named exchange")
	}
	if opts.ReuseChannel && cfg.Confirm {
		return nil, errors.New("rabbit: channel reuse requires unconfirmed, non-mandatory publishing")
	}
	if opts.CloseTimeout < 0 {
		return nil, errors.New("rabbit: negative close timeout")
	}
	if opts.CloseTimeout == 0 {
		opts.CloseTimeout = 5 * time.Second
	}
	uri, err := parseURL(cfg.URL)
	if err != nil {
		return nil, err
	}
	timeout := 30 * time.Second
	if uri.ConnectionTimeout != 0 {
		timeout = time.Duration(uri.ConnectionTimeout) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var socket net.Conn
	var stop func() bool
	conn, err := amqp.DialConfig(cfg.URL, amqp.Config{Locale: "en_US", Dial: func(network, address string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, address)
		if err == nil {
			socket = c
			stop = context.AfterFunc(ctx, func() { _ = c.Close() })
		}
		return c, err
	}})
	var ch *amqp.Channel
	if err == nil && (opts.DeclareDurableTopic || opts.ReuseChannel) {
		ch, err = conn.Channel()
		if err == nil && opts.DeclareDurableTopic {
			if e := ch.ExchangeDeclare(cfg.Exchange, amqp.ExchangeTopic, true, false, false, false, nil); e != nil {
				err = fmt.Errorf("rabbit: declare durable topic exchange: %w", e)
			}
		}
		if err == nil && !opts.ReuseChannel {
			err = ch.Close()
			ch = nil
		}
	}
	if stop != nil {
		stop()
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		if socket != nil {
			_ = socket.Close()
		}
		return nil, err
	}
	cfg.URL = "" // Do not retain the connection string.
	p := &Publisher{
		cfg: cfg, conn: conn, socket: socket, closeTimeout: opts.CloseTimeout,
		busy: make(chan struct{}, 1), done: make(chan struct{}),
	}
	if ch != nil {
		p.shared = ch
		p.channelErrors = ch.NotifyClose(make(chan *amqp.Error, 1))
	}
	return p, nil
}

// Publish sends msg.Body and AMQP properties without a queue.Message envelope.
// Headers allow up to 64 nested tables or arrays below the root table.
// Use int64 for header integers outside the signed 32-bit range.
// With channel reuse, a broker error may arrive after a successful write.
// Future calls then fail with queue.ErrClosed. Create a new publisher.
// Publish never retries. A timeout or disconnect can leave delivery uncertain.
// Canceling while waiting for a turn leaves the connection intact. Canceling
// in flight interrupts the connection; create a new publisher for future calls.
func (p *Publisher) Publish(ctx context.Context, routingKey string, msg amqp.Publishing) error {
	if err := validatePublishing(routingKey, msg); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		return queue.ErrClosed
	case p.busy <- struct{}{}:
	}
	defer func() { <-p.busy }()
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-p.done:
		return queue.ErrClosed
	default:
	}
	if p.conn.IsClosed() || p.shared != nil && p.shared.IsClosed() {
		return queue.ErrClosed
	}

	// amqp091-go's PublishWithContext ignores ctx. Channel open/close,
	// confirm selection and socket writes also need an interrupt.
	stop := context.AfterFunc(ctx, func() { _ = p.Close() })
	var err error
	if p.shared != nil {
		err = p.shared.PublishWithContext(ctx, p.cfg.Exchange, routingKey, false, false, msg)
	} else {
		err = publish(ctx, p.conn, p.cfg, routingKey, msg)
	}
	if !stop() {
		_ = p.Close() // Finish the interrupt before releasing the connection.
		return ctx.Err()
	}
	if err != nil {
		select {
		case <-p.done:
			return queue.ErrClosed
		default:
		}
		// A partial write can leave the stream unusable. Never replay it.
		if p.shared != nil && !p.shared.IsClosed() {
			_ = p.Close()
		}
	}
	return err
}

// amqp091-go silently truncates shortstr fields longer than 255 bytes.
func validatePublishing(routingKey string, msg amqp.Publishing) error {
	for _, s := range []string{
		routingKey, msg.ContentType, msg.ContentEncoding, msg.CorrelationId, msg.ReplyTo,
		msg.Expiration, msg.MessageId, msg.Type, msg.UserId, msg.AppId,
	} {
		if len(s) > 255 {
			return errors.New("rabbit: routing key or AMQP property exceeds 255 bytes")
		}
	}
	if err := validateHeader(msg.Headers, 0); err != nil {
		return err
	}
	return msg.Headers.Validate()
}

// Bound recursion before the driver's own recursive type check, including
// when a table or array contains itself.
func validateHeader(value any, depth int) error {
	if depth > 64 {
		switch value.(type) {
		case amqp.Table, []any:
			return errors.New("rabbit: AMQP headers exceed 64 nesting levels")
		}
	}
	switch v := value.(type) {
	case amqp.Table:
		for name, field := range v {
			if len(name) > 255 {
				return errors.New("rabbit: AMQP header name exceeds 255 bytes")
			}
			if err := validateHeader(field, depth+1); err != nil {
				return err
			}
		}
	case []any:
		for _, field := range v {
			if err := validateHeader(field, depth+1); err != nil {
				return err
			}
		}
	case int:
		if v < math.MinInt32 || v > math.MaxInt32 {
			return errors.New("rabbit: AMQP int header exceeds signed 32-bit range, use int64")
		}
	}
	return nil
}

// Close is idempotent and interrupts an active Publish. Wait for Publish to
// finish before calling Close if the application needs to drain its sends.
// Idle shutdown also reports any shared channel error received from the broker.
// A successful Close is not a publisher confirmation.
func (p *Publisher) Close() error {
	p.once.Do(func() {
		close(p.done)
		select {
		case p.busy <- struct{}{}:
			p.closeErr = p.closeIdle()
		default:
			p.closeErr = p.socket.Close()
		}
	})
	return p.closeErr
}

func (p *Publisher) closeIdle() error {
	// Channel.Close has no deadline, and AMQP heartbeats can reset
	// read deadlines. Interrupt the entire handshake on one budget.
	deadline := time.Now().Add(p.closeTimeout)
	interrupt := time.AfterFunc(time.Until(deadline), func() { _ = p.socket.Close() })
	defer interrupt.Stop()
	var channelErr error
	if p.shared != nil {
		channelErr = p.shared.Close()
	}
	connErr := p.conn.CloseDeadline(deadline)
	// Channel.Close can return nil if a broker exception already closed it.
	select {
	case cause := <-p.channelErrors:
		if cause != nil {
			channelErr = cause
		}
	default:
	}
	if channelErr != nil {
		return errors.Join(channelErr, connErr)
	}
	return connErr
}
