// Package rabbit transports queue messages using RabbitMQ AMQP 0-9-1.
package rabbit

import (
	"context"
	"errors"
	"net"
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

// Driver is a comparable handle. Copies share the connections and all
// synchronization state. The zero value behaves like a closed driver.
type Driver struct {
	*driverState
}

type driverState struct {
	conn          *amqp.Connection
	socket        net.Conn
	name, key     string
	openPublisher func(context.Context) (*Publisher, error)
	publisher     *Publisher // protected by turn
	turn          chan struct{}
	lifetime      context.Context
	stop          context.CancelFunc
	once          sync.Once
	closeErr      error
	consuming     atomic.Bool
	deadLetter    bool
}

var _ queue.Driver = (*Driver)(nil)

// New declares a durable, non-exclusive queue on the consumer connection.
// The first Publish opens a separate connection so a canceled write cannot
// disconnect a consumer. Setup uses the URL connection_timeout or 30s.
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
	conn, socket, err := connect(context.Background(), cfg.URL, func(conn *amqp.Connection) error {
		ch, err := conn.Channel()
		if err != nil {
			return err
		}
		defer ch.Close()
		var args amqp.Table
		if deadQueue != "" {
			if _, err = ch.QueueDeclare(deadQueue, true, false, false, false, nil); err != nil {
				return err
			}
			args = amqp.Table{"x-dead-letter-exchange": "", "x-dead-letter-routing-key": deadQueue}
		}
		_, err = ch.QueueDeclare(cfg.Queue, true, false, false, false, args)
		return err
	})
	if err != nil {
		return nil, err
	}
	if cfg.RoutingKey == "" {
		cfg.RoutingKey = cfg.Queue
	}
	lifetime, stop := context.WithCancel(context.Background())
	return &Driver{&driverState{
		conn: conn, socket: socket, name: cfg.Queue, key: cfg.RoutingKey, deadLetter: deadQueue != "",
		turn: make(chan struct{}, 1), lifetime: lifetime, stop: stop,
		openPublisher: func(ctx context.Context) (*Publisher, error) {
			return NewPublisher(ctx, PublisherConfig{URL: cfg.URL, Exchange: cfg.Exchange, Mandatory: true, Confirm: true})
		},
	}}, nil
}

// Publish serializes writes and confirms within ctx. Cancellation during a
// send discards the publishing connection. Only the next explicit call opens
// another one. An error matching queue.ErrPublishUnknown is not safe to replay.
func (d *Driver) Publish(ctx context.Context, msg queue.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d == nil || d.driverState == nil || d.conn.IsClosed() {
		return queue.ErrClosed
	}
	body, err := queue.Encode(msg)
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-d.lifetime.Done():
		return queue.ErrClosed
	case d.turn <- struct{}{}:
	}
	defer func() { <-d.turn }()
	if d.lifetime.Err() != nil {
		return queue.ErrClosed
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(d.lifetime, cancel)
	defer stop()
	if d.publisher == nil || d.publisher.closed() {
		d.publisher, err = d.openPublisher(ctx)
	}
	if err == nil {
		err = d.publisher.Publish(ctx, d.key, amqp.Publishing{
			ContentType: "application/json", DeliveryMode: amqp.Persistent,
			MessageId: msg.ID, Type: msg.Name, Body: body,
		})
	}
	if d.lifetime.Err() != nil && errors.Is(err, context.Canceled) {
		return errors.Join(queue.ErrClosed, err)
	}
	return err
}

// Consume holds one unacknowledged delivery at a time. By default a failure
// requeues the delivery and stops. With a dead queue, reject malformed and
// permanent failures without requeue and continue with the next delivery.
func (d *Driver) Consume(ctx context.Context, h queue.Handler) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d == nil || d.driverState == nil || d.conn.IsClosed() {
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
				if d.deadLetter && ctx.Err() == nil && (malformed || queue.IsPermanent(err)) {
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

// Close interrupts Publish and shares a five-second shutdown budget across
// both connections. Cancel and join Consume first to finish the active
// handler's ACK. Close is idempotent.
func (d *Driver) Close() error {
	if d == nil || d.driverState == nil {
		return nil
	}
	d.once.Do(func() {
		deadline := time.Now().Add(5 * time.Second)
		interrupt := time.AfterFunc(time.Until(deadline), func() { _ = d.socket.Close() })
		defer interrupt.Stop()
		d.stop()
		d.turn <- struct{}{} // wait for any interrupted publish to finish
		d.openPublisher = nil
		if d.publisher != nil {
			d.closeErr = d.publisher.closeBy(deadline)
		}
		d.closeErr = errors.Join(d.closeErr, d.conn.CloseDeadline(deadline))
	})
	return d.closeErr
}
