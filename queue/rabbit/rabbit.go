// Package rabbit transports queue messages using RabbitMQ AMQP 0-9-1.
package rabbit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hyperf/hf/queue"
	amqp "github.com/rabbitmq/amqp091-go"
)

type Config struct {
	URL   string
	Queue string
	// Defaults to the default exchange and the declared queue's name.
	// Custom exchanges and their bindings must already exist.
	Exchange   string
	RoutingKey string
}

// ErrUnroutable means the broker returned the mandatory publication.
var ErrUnroutable = errors.New("rabbit: unroutable message")

type Driver struct {
	conn                *amqp.Connection
	name, exchange, key string
	once                sync.Once
	closeErr            error
	consuming           atomic.Bool
	deadLetter          bool
}

var _ queue.Driver = (*Driver)(nil)

// New declares a durable, non-exclusive queue and opens one owned connection.
// Publish and Consume each use dedicated channels on this connection.
func New(cfg Config) (*Driver, error) {
	return open(cfg, "")
}

// NewWithDeadLetter declares a durable dead queue and routes malformed or
// permanent failures to it through the default exchange. Use a fresh source
// queue or one with matching arguments. Ordinary failures are still requeued.
func NewWithDeadLetter(cfg Config, deadQueue string) (*Driver, error) {
	if strings.TrimSpace(deadQueue) == "" || len(deadQueue) > 255 || deadQueue == cfg.Queue {
		return nil, errors.New("rabbit: require a distinct dead queue")
	}
	return open(cfg, deadQueue)
}

func parseURL(url string) (amqp.URI, error) {
	if !strings.HasPrefix(url, "amqp://") && !strings.HasPrefix(url, "amqps://") {
		return amqp.URI{}, errors.New("rabbit: expected AMQP URL")
	}
	uri, err := amqp.ParseURI(url)
	if err != nil {
		// A URL parse error can contain the password.
		return amqp.URI{}, errors.New("rabbit: invalid AMQP URL")
	}
	return uri, nil
}

func open(cfg Config, deadQueue string) (*Driver, error) {
	if strings.TrimSpace(cfg.Queue) == "" || len(cfg.Queue) > 255 || len(cfg.Exchange) > 255 || len(cfg.RoutingKey) > 255 {
		return nil, errors.New("rabbit: invalid queue or routing configuration")
	}
	if _, err := parseURL(cfg.URL); err != nil {
		return nil, err
	}
	conn, err := amqp.Dial(cfg.URL)
	if err != nil {
		return nil, err
	}
	ch, err := conn.Channel()
	if err == nil {
		var args amqp.Table
		if deadQueue != "" {
			_, err = ch.QueueDeclare(deadQueue, true, false, false, false, nil)
			args = amqp.Table{"x-dead-letter-exchange": "", "x-dead-letter-routing-key": deadQueue}
		}
		if err == nil {
			_, err = ch.QueueDeclare(cfg.Queue, true, false, false, false, args)
		}
		_ = ch.Close()
	}
	if err != nil {
		_ = conn.CloseDeadline(time.Now().Add(5 * time.Second))
		return nil, err
	}
	if cfg.RoutingKey == "" {
		cfg.RoutingKey = cfg.Queue
	}
	return &Driver{conn: conn, name: cfg.Queue, exchange: cfg.Exchange, key: cfg.RoutingKey, deadLetter: deadQueue != ""}, nil
}

func (d *Driver) Publish(ctx context.Context, msg queue.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.conn.IsClosed() {
		return queue.ErrClosed
	}
	body, err := queue.Encode(msg)
	if err != nil {
		return err
	}
	return publish(ctx, d.conn, PublisherConfig{Exchange: d.exchange, Mandatory: true, Confirm: true}, d.key, amqp.Publishing{
		ContentType: "application/json", DeliveryMode: amqp.Persistent,
		MessageId: msg.ID, Type: msg.Name, Body: body,
	})
}

func publish(ctx context.Context, conn *amqp.Connection, cfg PublisherConfig, key string, msg amqp.Publishing) (err error) {
	// A fresh channel isolates confirmations and returns, including after an
	// ambiguous timeout. Each notification channel buffers one publication.
	ch, err := conn.Channel()
	if err != nil {
		return err
	}
	defer func() {
		// Surface a broker exception during channel shutdown if there was
		// no confirmation to establish the outcome.
		if closeErr := ch.Close(); !cfg.Confirm && err == nil {
			err = closeErr
		}
	}()
	var returns chan amqp.Return
	var confirms chan amqp.Confirmation
	if cfg.Confirm {
		if err := ch.Confirm(false); err != nil {
			return err
		}
		returns = ch.NotifyReturn(make(chan amqp.Return, 1))
		confirms = ch.NotifyPublish(make(chan amqp.Confirmation, 1))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err = ch.PublishWithContext(ctx, cfg.Exchange, key, cfg.Mandatory, false, msg)
	if err != nil || !cfg.Confirm {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case c, ok := <-confirms:
		if !ok {
			return amqp.ErrClosed
		}
		if !c.Ack {
			return errors.New("rabbit: negative publisher confirm")
		}
		// RabbitMQ sends basic.return before basic.ack on this channel.
		select {
		case r, ok := <-returns:
			if !ok {
				return amqp.ErrClosed
			}
			return fmt.Errorf("%w: code %d", ErrUnroutable, r.ReplyCode)
		default:
			return nil
		}
	}
}

// Consume holds one unacknowledged delivery at a time. By default a failure
// requeues the delivery and stops. With a dead queue, reject malformed and
// permanent failures without requeue and continue with the next delivery.
func (d *Driver) Consume(ctx context.Context, h queue.Handler) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.conn.IsClosed() {
		return queue.ErrClosed
	}
	if h == nil {
		return errors.New("rabbit: missing handler")
	}
	if !d.consuming.CompareAndSwap(false, true) {
		return errors.New("rabbit: already consuming")
	}
	defer d.consuming.Store(false)
	ch, err := d.conn.Channel()
	if err != nil {
		return err
	}
	defer ch.Close()
	if err := ch.Qos(1, 0, false); err != nil {
		return err
	}
	rows, err := ch.Consume(d.name, "", false, false, false, false, nil)
	if err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case row, ok := <-rows:
			if err := ctx.Err(); err != nil {
				return err
			}
			if !ok {
				return amqp.ErrClosed
			}
			msg, err := queue.Decode(row.Body)
			malformed := err != nil
			if err == nil {
				err = h(ctx, msg)
			}
			if err != nil {
				if d.deadLetter && ctx.Err() == nil && (malformed || errors.Is(err, queue.ErrPermanent)) {
					if reject := row.Reject(false); reject != nil {
						return errors.Join(err, reject)
					}
					continue
				}
				if nack := row.Nack(false, true); nack != nil {
					return errors.Join(err, nack)
				}
				return err
			}
			if err := row.Ack(false); err != nil {
				return err
			}
		}
	}
}

// Close is idempotent. Cancel and join Consume first to finish the active
// handler's ACK before shutting down the connection.
func (d *Driver) Close() error {
	d.once.Do(func() { d.closeErr = d.conn.CloseDeadline(time.Now().Add(5 * time.Second)) })
	return d.closeErr
}
