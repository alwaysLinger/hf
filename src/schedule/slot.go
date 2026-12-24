package schedule

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/huangdijia/hyperf-go/src/queue"
	"github.com/redis/go-redis/v9"
)

// ErrSlotDone means a prior invocation completed the same UTC tick.
var ErrSlotDone = errors.New("schedule: slot already completed")

// SlotJob combines mutual exclusion with a completion marker for each tick.
// All replicas of a schedule must use the same dedicated lease key. The action
// must be idempotent if its effects survive a loss of the lease or reply.
type SlotJob struct {
	job *Job
}

// NewSlotJob shares the lease and renewal behavior of Job. Successful ticks
// are remembered in Redis for retention (whole milliseconds, at least 1s).
// The callback receives the scheduled UTC instant, not the actual start time.
func NewSlotJob(cfg Config, retention time.Duration, action func(context.Context, time.Time) error) (*SlotJob, error) {
	if cfg.Redis == nil || retention < time.Second || retention%time.Millisecond != 0 {
		return nil, errors.New("schedule: Redis and slot retention of at least one second in whole milliseconds required")
	}
	j, err := newJob(cfg, retention, action)
	if err != nil {
		return nil, err
	}
	return &SlotJob{job: j}, nil
}

// NewSlotPublisher snapshots a JSON payload at startup and emits a message
// with ID "<cfg.Name>:<unix-second>". Use a unique, stable schedule name in
// the target queue. The publisher belongs to the caller.
func NewSlotPublisher(cfg Config, retention time.Duration, publisher queue.Publisher, name string, payload any) (*SlotJob, error) {
	if publisher == nil || strings.TrimSpace(cfg.Name) != cfg.Name {
		return nil, errors.New("schedule: publisher and unpadded schedule name required")
	}
	// Reserve room for the longest signed int64 formatted by FormatInt.
	message, err := queue.NewMessage(cfg.Name+":-9223372036854775808", name, payload)
	if err != nil {
		return nil, err
	}
	return NewSlotJob(cfg, retention, func(ctx context.Context, tick time.Time) error {
		return publisher.Publish(ctx, queue.Message{
			ID:   slotKey(cfg.Name, tick),
			Name: name, Payload: bytes.Clone(message.Payload),
		})
	})
}

// Run waits for future slots. Busy or already completed slots are skipped.
// As with Job.Run, a failed action stops the loop. No automatic catch-up.
func (s *SlotJob) Run(ctx context.Context) error { return s.job.Run(ctx) }

// RunAt attempts one due tick, including an explicit backfill after failure.
// Only whole seconds matching the configured rule and zone are accepted.
func (s *SlotJob) RunAt(ctx context.Context, tick time.Time) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	tick = tick.UTC()
	if tick.IsZero() || tick.Nanosecond() != 0 || tick.After(time.Now()) {
		return errors.New("schedule: expected a due whole-second tick")
	}
	local := tick.In(s.job.spec.Location)
	candidates, err := s.job.Times(local.Add(-time.Duration(local.Second()) * time.Second))
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(candidates, tick.Equal) {
		return errors.New("schedule: tick does not match rule")
	}
	return s.job.runOnce(ctx, tick)
}

func slotKey(prefix string, tick time.Time) string {
	return prefix + ":" + strconv.FormatInt(tick.Unix(), 10)
}

var acquireSlot = redis.NewScript(`
if redis.call("EXISTS", KEYS[2]) == 1 then return -1 end
if redis.call("SET", KEYS[1], ARGV[1], "NX", "PX", ARGV[2]) then return 1 end
return 0`)

func claimSlot(ctx context.Context, c Config, marker, token string) error {
	status, err := acquireSlot.Run(ctx, c.Redis, []string{c.LeaseKey, marker}, token, c.TTL.Milliseconds()).Int()
	if err != nil {
		return err
	}
	switch status {
	case -1:
		return ErrSlotDone
	case 0:
		return ErrOverlap
	case 1:
		return nil
	default:
		return errors.New("schedule: unknown lease response")
	}
}
