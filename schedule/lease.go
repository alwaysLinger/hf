package schedule

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

var renew = redis.NewScript(`
if redis.call("GET",KEYS[1]) == ARGV[1] then
    return redis.call("PEXPIRE", KEYS[1], ARGV[2])
end
return 0`)

var release = redis.NewScript(`
if redis.call("GET",KEYS[1]) == ARGV[1] then
    if #KEYS == 2 then
        redis.call("SET", KEYS[2], "1", "PX", ARGV[2])
    end
    return redis.call("DEL", KEYS[1])
end
return 0`)

func (j *Job) leased(ctx context.Context, tick time.Time) (err error) {
	c := j.cfg
	token := rand.Text()
	start := time.Now()
	acquire, stop := context.WithTimeout(ctx, c.TTL)
	var marker string
	if j.retention > 0 {
		marker = slotKey(c.LeaseKey+":done", tick)
		err = claimSlot(acquire, c, marker, token)
	} else {
		var ok bool
		ok, err = c.Redis.SetNX(acquire, c.LeaseKey, token, c.TTL).Result()
		if err == nil && !ok {
			err = ErrOverlap
		}
	}
	stop()
	if err == ErrOverlap || err == ErrSlotDone {
		return err
	}
	if err != nil {
		return fmt.Errorf("schedule acquire: %w", err)
	}
	completed := false
	// Once acquired, compare-and-delete even on caller cancellation. A new
	// owner's token can never be deleted or extended by this invocation.
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), min(c.TTL, 2*time.Second))
		defer stop()
		keys := []string{c.LeaseKey}
		if completed && err == nil && marker != "" {
			// A stale owner cannot record completion after losing its lease.
			keys = append(keys, marker)
		}
		n, e := release.Run(cleanup, c.Redis, keys, token, j.retention.Milliseconds()).Int()
		if e != nil || n != 1 {
			err = errors.Join(err, fmt.Errorf("schedule release: %w", errors.Join(ErrLeaseLost, e)))
		}
	}()
	if time.Since(start) >= c.TTL {
		return ErrLeaseLost
	}

	work, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	watch, stopWatch := context.WithCancel(ctx)
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		c.maintain(watch, token, start, cancel)
	}()
	defer func() {
		stopWatch()
		<-joined
		if cause := context.Cause(work); cause != nil && !errors.Is(err, cause) {
			err = errors.Join(err, cause)
		}
	}()
	err = j.invoke(work, tick)
	completed = err == nil
	return err
}

// Use request start, not response time, as the conservative ownership clock.
// The independent deadline also cancels work if Redis stalls during renewal.
func (c Config) maintain(ctx context.Context, token string, start time.Time, cancel context.CancelCauseFunc) {
	for ctx.Err() == nil {
		expiry := start.Add(c.TTL)
		if !time.Now().Before(expiry) {
			cancel(ErrLeaseLost)
			return
		}
		fired := make(chan struct{})
		guard := time.AfterFunc(time.Until(expiry), func() { cancel(ErrLeaseLost); close(fired) })
		if waitUntil(ctx, start.Add(c.TTL/3)) != nil {
			if !guard.Stop() {
				<-fired
			}
			return
		}
		start = time.Now()
		renewCtx, stop := context.WithDeadline(ctx, expiry)
		n, err := renew.Run(renewCtx, c.Redis, []string{c.LeaseKey}, token, c.TTL.Milliseconds()).Int()
		stop()
		if !guard.Stop() {
			<-fired
			return
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil || n != 1 || !time.Now().Before(expiry) {
			cancel(fmt.Errorf("schedule renew: %w", errors.Join(ErrLeaseLost, err)))
			return
		}
	}
}
