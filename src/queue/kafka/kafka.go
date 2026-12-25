// Package kafka transports queue messages over Kafka's classic consumer groups.
package kafka

import (
	"context"
	"errors"
	"hash/crc32"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hyperf/hyperf-go/src/queue"
	"github.com/twmb/franz-go/pkg/kgo"
)

type Config struct {
	Brokers []string
	Topic   string
	Group   string // Required by Consume. Use a dedicated group for each subscription.
	// Key defaults to the event ID. Set it to a stable aggregate ID for ordered updates.
	// It must be safe to call concurrently and return a non-empty string.
	Key func(queue.Message) string
}

type Driver struct {
	cfg       Config
	producer  *kgo.Client
	life      context.Context
	stop      context.CancelFunc
	once      sync.Once
	consuming atomic.Bool
}

var _ queue.Driver = (*Driver)(nil)

// Match longlang/phpkafka's partition choice for nonempty keys on 64-bit PHP.
func partition(key []byte, n int) int { return int(crc32.ChecksumIEEE(key) % uint32(n)) }

// New does not create topics or contact the broker until first use.
func New(cfg Config) (*Driver, error) {
	if len(cfg.Brokers) == 0 || strings.TrimSpace(cfg.Topic) == "" {
		return nil, errors.New("kafka: missing brokers or topic")
	}
	cfg.Brokers = append([]string(nil), cfg.Brokers...)
	for _, b := range cfg.Brokers {
		if strings.TrimSpace(b) == "" {
			return nil, errors.New("kafka: empty broker")
		}
	}
	p, err := kgo.NewClient(kgo.SeedBrokers(cfg.Brokers...),
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.ProducerBatchCompression(kgo.NoCompression()),
		kgo.RecordPartitioner(kgo.StickyKeyPartitioner(partition)),
		kgo.RecordDeliveryTimeout(30*time.Second))
	if err != nil {
		return nil, err
	}
	life, stop := context.WithCancel(context.Background())
	return &Driver{cfg: cfg, producer: p, life: life, stop: stop}, nil
}

func (d *Driver) Publish(ctx context.Context, msg queue.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.life.Err() != nil {
		return queue.ErrClosed
	}
	value, err := queue.Encode(msg)
	if err != nil {
		return err
	}
	key := msg.ID
	if d.cfg.Key != nil {
		key = d.cfg.Key(msg)
	}
	if key == "" {
		return errors.New("kafka: empty message key")
	}
	r := &kgo.Record{Topic: d.cfg.Topic, Key: []byte(key), Value: value}
	return d.producer.ProduceSync(ctx, r).FirstErr()
}

// Consume owns one group session. Recreating it on every call discards any
// prefetched data from an earlier failure, so delivery resumes at the broker's
// committed offset even when the caller reuses the same Driver.
func (d *Driver) Consume(ctx context.Context, h queue.Handler) error {
	return d.consume(ctx, h, nil)
}

// ConsumeRebalancing lets the group transfer partitions during a handler.
// Revocation cancels the active delivery and prevents its late commit.
// On ErrRevoked, join again by calling ConsumeRebalancing with a live context.
func (d *Driver) ConsumeRebalancing(ctx context.Context, h queue.Handler) error {
	return d.consume(ctx, h, &deliveryFence{})
}

func (d *Driver) consume(ctx context.Context, h queue.Handler, fence *deliveryFence) error {
	if h == nil || strings.TrimSpace(d.cfg.Group) == "" {
		return errors.New("kafka: missing group or handler")
	}
	if d.life.Err() != nil {
		return queue.ErrClosed
	}
	if !d.consuming.CompareAndSwap(false, true) {
		return errors.New("kafka: already consuming")
	}
	defer d.consuming.Store(false)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(d.life, cancel)
	defer stop()
	opts := []kgo.Opt{
		kgo.SeedBrokers(d.cfg.Brokers...),
		kgo.ConsumerGroup(d.cfg.Group), kgo.ConsumeTopics(d.cfg.Topic),
		kgo.Balancers(kgo.RangeBalancer()), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.DisableAutoCommit(), kgo.BlockRebalanceOnPoll(),
	}
	if fence != nil {
		opts = append(opts, kgo.OnPartitionsRevoked(fence.revoke), kgo.OnPartitionsLost(fence.revoke))
	}
	c, err := kgo.NewClient(opts...)
	if err != nil {
		return err
	}
	defer c.CloseAllowingRebalance()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		f := c.PollRecords(ctx, 1)
		if err := ctx.Err(); err != nil {
			return err
		}
		if es := f.Errors(); len(es) > 0 {
			return es[0].Err
		}
		for _, r := range f.Records() {
			msg, err := queue.Decode(r.Value)
			if err != nil {
				return err
			}
			commit := func() error {
				// A normal stop may race with the last successful delivery.
				wait, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer done()
				return c.CommitRecords(wait, r)
			}
			if fence != nil {
				err = fence.handle(ctx, msg, h, c.AllowRebalance, commit)
			} else if err = h(ctx, msg); err == nil {
				err = commit()
			}
			if err != nil {
				return err
			}
		}
		c.AllowRebalance()
	}
}

// Close interrupts the active consumer and closes the producer. Wait for
// Consume to return before releasing dependencies still used by its handler.
func (d *Driver) Close() error {
	d.once.Do(func() { d.stop(); d.producer.Close() })
	return nil
}
