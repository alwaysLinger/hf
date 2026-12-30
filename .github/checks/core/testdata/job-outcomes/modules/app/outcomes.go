package app

import (
	"context"
	"errors"

	"github.com/hyperf/hf/queue"
	"github.com/redis/go-redis/v9"
)

type JobProbe struct {
	Calls, Closed int
	Cleanup       error
}

func NewJobProbe() *JobProbe { return new(JobProbe) }

type JobAttempt struct{ *JobProbe }

//hyperf:provide scoped
func NewJobAttempt(_ context.Context, p *JobProbe) (*JobAttempt, func() error, error) {
	return &JobAttempt{p}, func() error {
		p.Closed++
		return p.Cleanup
	}, nil
}

type Outcome struct{ Mode string }

//hyperf:job outcome
func RecordOutcome(ctx context.Context, id string, in Outcome, a *JobAttempt, client *redis.Client) error {
	a.Calls++
	switch in.Mode {
	case "temporary", "cleanup-timeout":
		if a.Calls == 1 {
			return errors.New("temporary failure")
		}
	case "exhaust":
		return errors.New("unavailable")
	case "permanent":
		return queue.ErrPermanent
	case "timeout":
		<-ctx.Done()
		return ctx.Err()
	case "panic":
		panic("job panic")
	}
	// Deliberately non-idempotent so replaying a committed job is observable.
	return client.Incr(ctx, id+"|commits").Err()
}
