package rabbit

import (
	"context"
	"crypto/tls"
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
	var ch *amqp.Channel
	conn, socket, err := connect(ctx, cfg.URL, func(conn *amqp.Connection) error {
		if !opts.DeclareDurableTopic && !opts.ReuseChannel {
			return nil
		}
		var err error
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
		return err
	})
	if err != nil {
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

// connect applies a single deadline to the TCP dial, protocol handshake
// and topology setup. Socket closure also interrupts synchronous AMQP calls.
func connect(ctx context.Context, url string, setup func(*amqp.Connection) error) (*amqp.Connection, net.Conn, error) {
	uri, err := parseURL(url)
	if err != nil {
		return nil, nil, err
	}
	timeout := 30 * time.Second
	if uri.ConnectionTimeout != 0 {
		timeout = time.Duration(uri.ConnectionTimeout) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var socket net.Conn
	var stop func() bool
	cfg := amqp.Config{Locale: "en_US"}
	if uri.Scheme == "amqps" && uri.CACertFile == "" && uri.CertFile == "" && uri.KeyFile == "" {
		// Let crypto/tls use the system roots at verification time. Loading a
		// separate copy before ClientHello cannot be interrupted by the socket.
		cfg.TLSClientConfig = &tls.Config{ServerName: uri.ServerName}
	}
	cfg.Dial = func(network, address string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, address)
		if err == nil {
			socket = c
			stop = context.AfterFunc(ctx, func() { _ = c.Close() })
		} else if e, ok := err.(net.Error); ok && e.Timeout() {
			// The socket deadline can fire before the context timer.
			if end, ok := ctx.Deadline(); ok && !time.Now().Before(end) {
				err = errors.Join(context.DeadlineExceeded, err)
			}
		}
		return c, err
	}
	conn, err := amqp.DialConfig(url, cfg)
	if err == nil {
		err = setup(conn)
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
		return nil, nil, err
	}
	return conn, socket, nil
}

func (p *Publisher) closed() bool {
	select {
	case <-p.done:
		return true
	default:
		return p.conn.IsClosed() || p.shared != nil && p.shared.IsClosed()
	}
}

// Publish sends msg.Body and AMQP properties without a queue.Message envelope.
// Headers allow up to 64 nested tables or arrays below the root table.
// Use int64 for header integers outside the signed 32-bit range.
// With channel reuse, a broker error may arrive after a successful write.
// Future calls then fail with queue.ErrClosed. Create a new publisher.
// Publish never retries. After a write, lost confirmation or a failed write
// returns an error matching queue.ErrPublishUnknown and the underlying cause.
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
	if p.closed() {
		return queue.ErrClosed
	}

	// amqp091-go's PublishWithContext ignores ctx. Channel open/close,
	// confirm selection and socket writes also need an interrupt.
	stop := context.AfterFunc(ctx, func() { _ = p.Close() })
	state := writing
	var err error
	if p.shared != nil {
		err = p.shared.PublishWithContext(ctx, p.cfg.Exchange, routingKey, false, false, msg)
	} else {
		state, err = publish(ctx, p.conn, p.cfg, routingKey, msg)
	}
	if !stop() || ctx.Err() != nil {
		_ = p.Close() // Finish the interrupt before releasing the connection.
		if state != answered {
			err = ctx.Err()
		}
	} else if err != nil && state != answered {
		select {
		case <-p.done:
			err = queue.ErrClosed
		default:
		}
		if p.shared != nil && !p.shared.IsClosed() {
			_ = p.Close()
		}
	}
	if state == writing && err != nil {
		return errors.Join(queue.ErrPublishUnknown, err)
	}
	return err
}

type publishState uint8

const (
	beforeWrite publishState = iota
	writing
	answered
)

func publish(ctx context.Context, conn *amqp.Connection, cfg PublisherConfig, key string, msg amqp.Publishing) (state publishState, err error) {
	ch, err := conn.Channel()
	if err != nil {
		return beforeWrite, err
	}
	defer func() {
		// A confirm or rejection remains authoritative even if channel
		// shutdown is interrupted. Without confirms, report close failures.
		if closeErr := ch.Close(); !cfg.Confirm && err == nil {
			err = closeErr
		}
	}()
	var returns chan amqp.Return
	var confirms chan amqp.Confirmation
	var failures <-chan *amqp.Error
	if cfg.Confirm {
		if err := ch.Confirm(false); err != nil {
			return beforeWrite, err
		}
		returns = ch.NotifyReturn(make(chan amqp.Return, 1))
		confirms = ch.NotifyPublish(make(chan amqp.Confirmation, 1))
		failures = ch.NotifyClose(make(chan *amqp.Error, 1))
	}
	if err := ctx.Err(); err != nil {
		return beforeWrite, err
	}
	err = ch.PublishWithContext(ctx, cfg.Exchange, key, cfg.Mandatory, false, msg)
	if err != nil || !cfg.Confirm {
		return writing, err
	}
	// Closing the socket on cancellation closes both notification channels.
	// Drain any buffered answer first. basic.return precedes basic.ack.
	c, ok := <-confirms
	select {
	case r, returned := <-returns:
		if returned {
			return answered, fmt.Errorf("%w: code %d", ErrUnroutable, r.ReplyCode)
		}
	default:
	}
	if !ok {
		// A rejected exchange or denied publication closes this channel
		// with a protocol error instead of sending a negative confirm.
		if e := <-failures; e != nil && e.Server {
			switch e.Code {
			case amqp.NotFound, amqp.AccessRefused, amqp.PreconditionFailed:
				return answered, e
			}
		}
		return writing, amqp.ErrClosed
	}
	if !c.Ack {
		return answered, errors.New("rabbit: negative publisher confirm")
	}
	return answered, nil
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
	return p.closeBy(time.Now().Add(p.closeTimeout))
}

func (p *Publisher) closeBy(deadline time.Time) error {
	p.once.Do(func() {
		close(p.done)
		select {
		case p.busy <- struct{}{}:
			p.closeErr = p.closeIdle(deadline)
		default:
			p.closeErr = p.socket.Close()
		}
	})
	return p.closeErr
}

func (p *Publisher) closeIdle(deadline time.Time) error {
	// Channel.Close has no deadline, and AMQP heartbeats can reset
	// read deadlines. Interrupt the entire handshake on one budget.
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
