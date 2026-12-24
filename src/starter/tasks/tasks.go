// Package tasks integrates the starter's string jobs with the reliable queue,
// Redis Streams, distributed cron slots and trace propagation.
package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/huangdijia/hyperf-go/src/queue"
	"github.com/huangdijia/hyperf-go/src/queue/redisstream"
	"github.com/huangdijia/hyperf-go/src/queue/reliable"
	"github.com/huangdijia/hyperf-go/src/telemetry"
	"github.com/redis/go-redis/v9"
)

var (
	ErrInvalid  = errors.New("tasks: invalid configuration, ID or value")
	ErrConflict = errors.New("tasks: ID already in use")
	ErrNotFound = errors.New("tasks: result not found")

	userID = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$")
	tickID = regexp.MustCompile("^tick:[0-9]{1,19}$")
)

const jobName = "jobs"

// Tasks is safe to share. Redis and the optional recorder belong to the caller.
type Tasks struct {
	cfg      reliable.Config
	producer *reliable.Queue
	rec      *telemetry.Recorder
}

// New prepares the producer without creating streams or starting background work.
// Give all processes of one application a shared, dedicated prefix.
func New(client *redis.Client, prefix string, rec *telemetry.Recorder) (*Tasks, error) {
	if prefix == "" {
		return nil, ErrInvalid
	}
	cfg := reliable.Config{
		Redis: client, Prefix: prefix + ":tasks", Attempts: 3, Backoff: time.Second,
		Timeout: 2 * time.Second, Lease: 5 * time.Second, Retention: 24 * time.Hour,
	}
	q, err := reliable.New(cfg)
	if err != nil {
		return nil, errors.Join(ErrInvalid, err)
	}
	return &Tasks{cfg: cfg, producer: q, rec: rec}, nil
}

func validValue(value string) bool {
	return len(value) > 0 && len(value) <= 4096 && utf8.ValidString(value)
}

func validID(id string) bool { return userID.MatchString(id) || tickID.MatchString(id) }

func (t *Tasks) resultKey(id string) string { return t.cfg.Prefix + "|result|" + id }

// Result returns ErrNotFound until a worker has committed the result.
func (t *Tasks) Result(ctx context.Context, id string) (string, error) {
	if !validID(id) {
		return "", ErrInvalid
	}
	return telemetry.Measure(ctx, t.rec, "redis", "jobs.result", func(ctx context.Context) (string, error) {
		v, err := t.cfg.Redis.Get(ctx, t.resultKey(id)).Result()
		if errors.Is(err, redis.Nil) {
			return "", ErrNotFound
		}
		return v, err
	})
}

// Publish enqueues a string once per ID. Retries with the same value retain
// the first producer's trace. IDs containing ':' are reserved for schedules.
func (t *Tasks) Publish(ctx context.Context, id, value string) error {
	if !userID.MatchString(id) || !validValue(value) {
		return ErrInvalid
	}
	return t.publish(ctx, id, value)
}

func (t *Tasks) publish(ctx context.Context, id, value string) error {
	_, err := telemetry.Measure(ctx, t.rec, "producer", "jobs.publish", func(ctx context.Context) (struct{}, error) {
		return struct{}{}, t.enqueue(ctx, id, value)
	})
	return err
}

func (t *Tasks) enqueue(ctx context.Context, id, value string) error {
	// Results outlive the queue's successful job retention period.
	old, err := t.cfg.Redis.Get(ctx, t.resultKey(id)).Result()
	if err == nil {
		return compare(old, value)
	}
	if !errors.Is(err, redis.Nil) {
		return err
	}
	msg, err := telemetry.Job(ctx, id, jobName, value)
	if err != nil {
		return err
	}
	if err = t.producer.Publish(ctx, msg); !errors.Is(err, reliable.ErrConflict) {
		return err
	}
	// A retry may have new trace metadata. Compare only the business value
	// of the authoritative record, without recording a fictitious delivery.
	record, err := t.producer.Lookup(ctx, id)
	if err != nil {
		return err
	}
	if record.State == "dead" {
		return ErrConflict
	}
	return (*telemetry.Recorder)(nil).JobHandler(func(_ context.Context, m queue.Message) error {
		body, err := decode(m)
		if err != nil {
			return err
		}
		return compare(body, value)
	})(ctx, record.Message)
}

func compare(old, value string) error {
	if old != value {
		return ErrConflict
	}
	return nil
}

func decode(m queue.Message) (string, error) {
	var value string
	if m.Name != jobName || !validID(m.ID) || json.Unmarshal(m.Payload, &value) != nil || !validValue(value) {
		return "", queue.Permanent(ErrInvalid)
	}
	return value, nil
}

func (t *Tasks) handle(ctx context.Context, m queue.Message) error {
	value, err := decode(m)
	if err != nil {
		return err
	}
	_, err = telemetry.Measure(ctx, t.rec, "redis", "jobs.commit", func(ctx context.Context) (bool, error) {
		key := t.resultKey(m.ID)
		inserted, err := t.cfg.Redis.SetNX(ctx, key, value, 0).Result()
		if err != nil || inserted {
			return inserted, err
		}
		// A lost acknowledgment can repeat the handler after the first SETNX.
		old, err := t.cfg.Redis.Get(ctx, key).Result()
		if err == nil && old != value {
			return false, queue.Permanent(ErrConflict)
		}
		return false, err
	})
	return err
}

// Work pumps due jobs and consumes their delivery tickets until cancellation
// or failure. It closes only its own stream driver on exit.
func (t *Tasks) Work(ctx context.Context) error {
	cfg := t.cfg
	driver, err := redisstream.New(redisstream.Config{
		Client: cfg.Redis, Stream: cfg.Prefix + "|stream", Group: jobName,
	})
	if err != nil {
		return err
	}
	defer driver.Close()
	cfg.Driver, cfg.Handler = driver, t.rec.JobHandler(t.handle)
	q, err := reliable.New(cfg)
	if err != nil {
		return err
	}
	return q.Run(ctx, 50*time.Millisecond, 32)
}
