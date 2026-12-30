// Package ticks registers a command. Nothing runs when the application boots.
package ticks

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"
	_ "time/tzdata"

	redisconfig "github.com/hyperf/hf/components/redis"
	"github.com/hyperf/hf/schedule"
	"github.com/redis/go-redis/v9"
)

// Replicas share one lease. Keep the UTC slot as the business idempotency
// key too, since a crash can happen before Redis records completion.
func billing(rc *redis.Client, prefix string, action func(context.Context, time.Time) error) (*schedule.SlotJob, error) {
	return schedule.NewSlotJob(schedule.Config{
		Name: "billing", Rule: "0 9 * * *", Zone: "Asia/Shanghai",
		Redis: rc, LeaseKey: prefix + ":ticks:billing", TTL: 30 * time.Second,
	}, 48*time.Hour, action)
}

//hyperf:command ticks run
//hf:summary Run billing daily at 09:00 Shanghai time or backfill one due slot.
//hf:usage ticks run [RFC3339]
//hf:example ticks run 2025-01-06T09:00:00+08:00
func Run(ctx context.Context, args []string, rc *redis.Client, cfg *redisconfig.ClientOptions) (string, error) {
	if len(args) > 1 {
		return "", errors.New("usage: ticks run [RFC3339]")
	}
	if os.Getenv("HF_EXAMPLES_REDIS") != "1" || rc.Options().Addr != "127.0.0.1:16379" || cfg.Prefix == "" || cfg.Prefix == "app" {
		return "", errors.New("ticks requires HF_EXAMPLES_REDIS=1, isolated Redis on 127.0.0.1:16379 and a dedicated redis.prefix")
	}
	job, err := billing(rc, cfg.Prefix, func(ctx context.Context, tick time.Time) error {
		slog.InfoContext(ctx, "billing", "slot", tick)
		return ctx.Err()
	})
	if err != nil {
		return "", err
	}
	if len(args) == 0 {
		// HF cancels ctx on SIGTERM or interrupt. Run waits for the action and
		// lease cleanup before the container closes the borrowed Redis client.
		return "", job.Run(ctx)
	}
	tick, err := time.Parse(time.RFC3339, args[0])
	if err != nil {
		return "", err
	}
	switch err := job.RunAt(ctx, tick); err {
	case nil:
		return "completed", nil
	case schedule.ErrSlotDone:
		return "already completed", nil
	default:
		return "", err
	}
}
