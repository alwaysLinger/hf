// Package schedule provides per-job cron dispatch and optional Redis leases.
package schedule

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/robfig/cron/v3"
)

var (
	// ErrOverlap indicates that another invocation or scheduler is active.
	ErrOverlap = errors.New("schedule: already running")
	// ErrLeaseLost means continued exclusive ownership could not be verified.
	ErrLeaseLost = errors.New("schedule: lease lost")
	parser       = cron.NewParser(cron.SecondOptional | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	// Numeric five/six field subset. N/step is ambiguous across parsers.
	field = regexp.MustCompile(`^(\*(/[0-9]+)?|[0-9]+(-[0-9]+(/[0-9]+)?)?(,[0-9]+(-[0-9]+(/[0-9]+)?)?)*)$`)
)

// Config selects Hyperf-compatible parsing by default. Set Native for robfig
// day matching and normalized seconds. Zone defaults to UTC. For a distributed
// lease set Redis, LeaseKey and TTL together. The client belongs to the caller.
type Config struct {
	Name     string
	Rule     string
	Zone     string
	Native   bool
	Redis    *redis.Client
	LeaseKey string
	TTL      time.Duration
}

// Job serializes invocations on the same instance. Do not copy a Job.
type Job struct {
	cfg          Config
	spec         *cron.SpecSchedule
	seconds      []int
	action       func(context.Context, time.Time) error
	retention    time.Duration
	active, loop atomic.Bool
}

func New(cfg Config, action func(context.Context) error) (*Job, error) {
	if action == nil {
		return nil, errors.New("schedule: name and action required")
	}
	return newJob(cfg, 0, func(ctx context.Context, _ time.Time) error { return action(ctx) })
}

func newJob(cfg Config, retention time.Duration, action func(context.Context, time.Time) error) (*Job, error) {
	if strings.TrimSpace(cfg.Name) == "" || action == nil {
		return nil, errors.New("schedule: name and action required")
	}
	if cfg.Redis == nil {
		if cfg.TTL != 0 || cfg.LeaseKey != "" {
			return nil, errors.New("schedule: Redis client required")
		}
	} else if strings.TrimSpace(cfg.LeaseKey) == "" || cfg.TTL < 3*time.Millisecond || cfg.TTL%time.Millisecond != 0 {
		return nil, errors.New("schedule: lease key and whole-millisecond TTL of at least 3ms required")
	}
	if cfg.Zone == "" {
		cfg.Zone = "UTC"
	}
	loc, err := time.LoadLocation(cfg.Zone)
	if err != nil {
		return nil, fmt.Errorf("schedule zone: %w", err)
	}
	fields := strings.Fields(cfg.Rule)
	if len(fields) < 5 || len(fields) > 6 || strings.Contains(cfg.Rule, "=") {
		return nil, errors.New("schedule: use five or six fields and set Zone separately")
	}
	for _, f := range fields {
		if !cfg.Native && !field.MatchString(f) {
			return nil, fmt.Errorf("schedule: unsupported Hyperf field %q", f)
		}
	}
	parsed, err := parser.Parse(strings.Join(fields, " "))
	if err != nil {
		return nil, fmt.Errorf("schedule rule: %w", err)
	}
	spec := parsed.(*cron.SpecSchedule)
	spec.Location = loc
	j := &Job{cfg: cfg, spec: spec, action: action, retention: retention}
	if !cfg.Native && len(fields) == 6 && strings.Contains(fields[0], ",") {
		// A bit set alone loses multiplicity and source order.
		for _, part := range strings.Split(fields[0], ",") {
			p, err := parser.Parse(part + " * * * * *")
			if err != nil {
				return nil, err
			}
			j.addSeconds(p.(*cron.SpecSchedule).Second)
		}
	} else {
		j.addSeconds(spec.Second)
	}
	return j, nil
}

func (j *Job) addSeconds(bits uint64) {
	for s := range 60 {
		if bits&(1<<s) != 0 {
			j.seconds = append(j.seconds, s)
		}
	}
}

// Times returns candidates within the supplied real minute, in the configured
// zone. Hyperf mode preserves list order and repeated seconds for inspection.
func (j *Job) Times(minute time.Time) ([]time.Time, error) {
	m := minute.In(j.spec.Location)
	if m.Second() != 0 || m.Nanosecond() != 0 {
		return nil, errors.New("schedule: expected a minute boundary")
	}
	times := []time.Time{}
	s := j.spec
	if j.cfg.Native {
		first := s.Next(m.Add(-time.Second))
		if first.IsZero() || !first.Before(m.Add(time.Minute)) {
			return times, nil
		}
	} else if s.Month&(1<<m.Month()) == 0 || s.Dom&(1<<m.Day()) == 0 || s.Dow&(1<<m.Weekday()) == 0 ||
		s.Hour&(1<<m.Hour()) == 0 || s.Minute&(1<<m.Minute()) == 0 {
		return times, nil
	}
	for _, second := range j.seconds {
		times = append(times, m.Add(time.Duration(second)*time.Second))
	}
	return times, nil
}

// Run waits for future ticks. It skips overlaps, duplicate instants and missed
// ticks. Cancellation or any other error stops the loop after the action exits.
func (j *Job) Run(ctx context.Context) error {
	if !j.loop.CompareAndSwap(false, true) {
		return ErrOverlap
	}
	defer j.loop.Store(false)
	after := time.Now()
	for ctx.Err() == nil {
		now := time.Now().In(j.spec.Location)
		minute := now.Add(-time.Duration(now.Second())*time.Second - time.Duration(now.Nanosecond()))
		candidates, err := j.Times(minute)
		if err != nil {
			return err
		}
		slices.SortFunc(candidates, time.Time.Compare)
		for _, tick := range slices.Compact(candidates) {
			if !tick.After(after) {
				continue
			}
			if err = waitUntil(ctx, tick); err != nil {
				return err
			}
			if time.Since(tick) >= time.Second {
				continue
			}
			if err = j.runOnce(ctx, tick.UTC()); err != nil && err != ErrOverlap && err != ErrSlotDone {
				return err
			}
			after = time.Now()
		}
		if err = waitUntil(ctx, minute.Add(time.Minute)); err != nil {
			return err
		}
	}
	return context.Cause(ctx)
}

func waitUntil(ctx context.Context, t time.Time) error {
	timer := time.NewTimer(time.Until(t))
	defer timer.Stop()
	select {
	case <-timer.C:
		return context.Cause(ctx)
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// RunOnce requests immediate execution with the same overlap and lease policy
// as Run. The callback must honor cancellation. A panic becomes an error.
func (j *Job) RunOnce(ctx context.Context) error {
	return j.runOnce(ctx, time.Time{})
}

func (j *Job) runOnce(ctx context.Context, tick time.Time) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if !j.active.CompareAndSwap(false, true) {
		return ErrOverlap
	}
	defer j.active.Store(false)
	if j.cfg.Redis != nil {
		return j.leased(ctx, tick)
	}
	return j.invoke(ctx, tick)
}

func (j *Job) invoke(ctx context.Context, tick time.Time) (err error) {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("schedule %q panic: %v\n%s", j.cfg.Name, p, debug.Stack())
		}
	}()
	if err = j.action(ctx, tick); err != nil {
		return fmt.Errorf("schedule %q: %w", j.cfg.Name, err)
	}
	return context.Cause(ctx)
}
