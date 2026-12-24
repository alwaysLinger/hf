package tasks

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/huangdijia/hyperf-go/src/schedule"
)

const everySecond = "* * * * * *"

func slotID(tick time.Time) string { return "tick:" + strconv.FormatInt(tick.Unix(), 10) }

func (t *Tasks) slots(rule string) (*schedule.SlotJob, error) {
	job, err := schedule.NewSlotJob(schedule.Config{
		Name: "tick", Rule: rule, Zone: "UTC", Redis: t.cfg.Redis,
		LeaseKey: t.cfg.Prefix + "|schedule", TTL: t.cfg.Lease,
	}, t.cfg.Retention, func(ctx context.Context, tick time.Time) error {
		return t.publish(ctx, slotID(tick), "scheduled")
	})
	if err != nil {
		return nil, errors.Join(ErrInvalid, err)
	}
	return job, nil
}

// Schedule dispatches future UTC cron slots. With once it triggers the current
// second immediately, as ScheduleOnce does. Each prefix has one schedule.
func (t *Tasks) Schedule(ctx context.Context, rule string, once bool) error {
	if once {
		_, err := t.ScheduleOnce(ctx, rule)
		return err
	}
	job, err := t.slots(rule)
	if err != nil {
		return err
	}
	return job.Run(ctx)
}

// ScheduleOnce validates the configured rule, then forces the current UTC
// second even outside the cron window. Its ID also identifies the result of
// a successful dispatch by a different scheduler for the very same second.
func (t *Tasks) ScheduleOnce(ctx context.Context, rule string) (string, error) {
	if _, err := t.slots(rule); err != nil {
		return "", err
	}
	return t.runAt(ctx, time.Now().UTC().Truncate(time.Second))
}

func (t *Tasks) runAt(ctx context.Context, tick time.Time) (string, error) {
	job, err := t.slots(everySecond)
	if err != nil {
		return "", err
	}
	if err = job.RunAt(ctx, tick); err != nil && !errors.Is(err, schedule.ErrSlotDone) {
		return "", err
	}
	return slotID(tick), nil
}
