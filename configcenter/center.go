// Package configcenter polls versioned configuration and publishes only
// snapshots accepted by the application. Each Center manages one logical source.
package configcenter

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"time"
)

type Snapshot struct {
	Version string
	Data    []byte
}

func (s Snapshot) clone() Snapshot { return Snapshot{s.Version, bytes.Clone(s.Data)} }

type Source interface {
	Fetch(context.Context) (Snapshot, error)
}

type SourceFunc func(context.Context) (Snapshot, error)

func (f SourceFunc) Fetch(ctx context.Context) (Snapshot, error) {
	if f == nil {
		return Snapshot{}, ErrInvalid
	}
	return f(ctx)
}

var (
	ErrNotFound  = errors.New("configcenter: configuration not found")
	ErrInvalid   = errors.New("configcenter: invalid configuration or response")
	ErrConflict  = errors.New("configcenter: version conflict")
	ErrRunning   = errors.New("configcenter: poll loop already running")
	errUnchanged = errors.New("configcenter: not modified")
)

type Center struct {
	source  Source
	apply   func(context.Context, Snapshot) error
	current atomic.Pointer[releases]
	limit   int
	running atomic.Bool
	gate    chan struct{}
}

// releases is immutable after Store. Readers never block a remote fetch.
// history[0] is current, and older entries are unique by source version.
type releases struct {
	history []Snapshot
	pinned  bool
}

// New requires an apply callback. Validate first and replace atomically. On
// error, the callback must leave its own state intact. It may call Current,
// Versions and Pinned but must not re-enter mutation methods on this center.
func New(source Source, apply func(context.Context, Snapshot) error) (*Center, error) {
	return newCenter(source, apply, 1)
}

// NewWithHistory retains the last limit distinct releases (2..64) including
// the active one, in memory. The source must give identical data for a given
// version. A body may contain at most 4 MiB and a version at most 4096 bytes.
func NewWithHistory(source Source, apply func(context.Context, Snapshot) error, limit int) (*Center, error) {
	if limit < 2 || limit > 64 {
		return nil, ErrInvalid
	}
	return newCenter(source, apply, limit)
}

func newCenter(source Source, apply func(context.Context, Snapshot) error, limit int) (*Center, error) {
	if source == nil || apply == nil {
		return nil, ErrInvalid
	}
	return &Center{source: source, apply: apply, gate: make(chan struct{}, 1), limit: limit}, nil
}

// Current returns a copy. It remains available while a refresh is in progress.
func (c *Center) Current() (Snapshot, bool) {
	s := c.current.Load()
	if s == nil {
		return Snapshot{}, false
	}
	return s.history[0].clone(), true
}

// Versions returns distinct retained versions, active first, without their data.
func (c *Center) Versions() []string {
	v, _ := c.Status()
	return v
}

// Status reads versions and pin state from the same immutable release.
func (c *Center) Status() ([]string, bool) {
	r := c.current.Load()
	if r == nil {
		return nil, false
	}
	v := make([]string, len(r.history))
	for i, s := range r.history {
		v[i] = s.Version
	}
	return v, r.pinned
}

// Pinned reports whether automatic and manual refreshes are suspended after a local rollback.
func (c *Center) Pinned() bool {
	s := c.current.Load()
	return s != nil && s.pinned
}

func (c *Center) acquire(ctx context.Context) error {
	if c.gate == nil {
		return ErrInvalid
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case c.gate <- struct{}{}:
	}
	if err := ctx.Err(); err != nil {
		c.release()
		return err
	}
	return nil
}
func (c *Center) release() { <-c.gate }

// Refresh serializes fetch and apply. A version becomes visible only after a
// successful callback. When pinned, no fetch occurs and Refresh returns false.
func (c *Center) Refresh(ctx context.Context) (bool, error) {
	changed, _, err := c.refresh(ctx)
	return changed, err
}

// Decide confirmation under the same gate as Rollback and Resume. A pinned
// skip and a matching release both leave Current unchanged, but only the
// latter acknowledges an Apollo notification.
func (c *Center) refresh(ctx context.Context) (changed, confirmed bool, err error) {
	if err := c.acquire(ctx); err != nil {
		return false, false, err
	}
	defer c.release()
	if c.Pinned() {
		return false, false, nil
	}
	changed, err = c.fetch(ctx)
	return changed, err == nil, err
}

// Rollback selects a retained release only if expectedVersion is still
// active. The change is local, stays pinned until Resume, and is lost on
// restart. All candidates go through the original apply callback.
func (c *Center) Rollback(ctx context.Context, expectedVersion, targetVersion string) error {
	if err := c.acquire(ctx); err != nil {
		return err
	}
	defer c.release()
	old := c.current.Load()
	if old == nil || old.history[0].Version != expectedVersion || targetVersion == expectedVersion {
		return ErrConflict
	}
	for _, s := range old.history[1:] {
		if s.Version == targetVersion {
			return c.publish(ctx, old, s, true)
		}
	}
	return ErrNotFound
}

// Resume refetches the source for the expected pinned version. Fetch or
// validation failure leaves the pin and the last good state intact.
func (c *Center) Resume(ctx context.Context, expectedVersion string) error {
	if err := c.acquire(ctx); err != nil {
		return err
	}
	defer c.release()
	old := c.current.Load()
	if old == nil || !old.pinned || old.history[0].Version != expectedVersion {
		return ErrConflict
	}
	_, err := c.fetch(ctx)
	return err
}

func (c *Center) fetch(ctx context.Context) (bool, error) {
	old := c.current.Load()
	var next Snapshot
	var err error
	if a, ok := c.source.(interface {
		fetchAfter(context.Context, string) (Snapshot, error)
	}); ok && old != nil {
		next, err = a.fetchAfter(ctx, old.history[0].Version)
		if errors.Is(err, errUnchanged) {
			next, err = old.history[0], nil
		}
	} else {
		next, err = c.source.Fetch(ctx)
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		return false, err
	}
	if next.Version == "" || c.limit > 1 && (len(next.Data) > maxResponse || len(next.Version) > 4096) {
		return false, ErrInvalid
	}
	if old != nil {
		for i, s := range old.history {
			if next.Version != s.Version {
				continue
			}
			if !bytes.Equal(next.Data, s.Data) {
				return false, ErrConflict
			}
			if i == 0 {
				if old.pinned {
					c.current.Store(&releases{history: old.history})
				}
				return false, nil
			}
			break
		}
	}
	err = c.publish(ctx, old, next.clone(), false)
	return err == nil, err
}

func (c *Center) publish(ctx context.Context, old *releases, next Snapshot, pin bool) error {
	history := []Snapshot{next}
	if old != nil {
		for _, s := range old.history {
			if len(history) == c.limit {
				break
			}
			if s.Version != next.Version {
				history = append(history, s)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.apply(ctx, next.clone()); err != nil {
		return err
	}
	// A successful callback committed the application state. Do not reverse
	// that decision if cancellation arrived while it was committing.
	c.current.Store(&releases{history: history, pinned: pin})
	return nil
}

// Run refreshes immediately and waits interval after each attempt. A failed
// refresh reports to onError if supplied and retries without discarding Current.
func (c *Center) Run(ctx context.Context, interval time.Duration, onError func(error)) error {
	return c.run(ctx, interval, onError, func() (bool, error) {
		_, err := c.Refresh(ctx)
		return false, err
	})
}

// RunApollo long polls the single Apollo or *Apollo bound to c. It
// refreshes first, then waits from notification ID -1. Only a successful
// refresh (including a matching release) advances the local cursor.
// While pinned, no new poll starts. Errors are reported synchronously to
// onError if supplied. Errors, empty polls and pins wait a positive retry
// interval. Concurrent calls to RunApollo or Run return ErrRunning.
// Invalid sources or intervals return ErrInvalid. Cancel ctx to stop
// and wait for the call to return before releasing the borrowed client.
func (c *Center) RunApollo(ctx context.Context, retry time.Duration, onError func(error)) error {
	var a *Apollo
	switch source := c.source.(type) {
	case Apollo:
		a = &source
	case *Apollo:
		a = source
	}
	if a == nil || !a.valid() {
		return ErrInvalid
	}
	if _, err := baseURL(a.URL); err != nil {
		return err
	}

	after := int64(-1)
	ready := false
	return c.run(ctx, retry, onError, func() (bool, error) {
		if c.Pinned() {
			return false, nil
		}
		next := after
		if ready {
			// Wait outside the gate so manual refresh and rollback can proceed.
			id, err := a.Wait(ctx, after)
			if err != nil || id == after {
				return false, err
			}
			next = id
		}
		_, confirmed, err := c.refresh(ctx)
		if confirmed {
			ready, after = true, next
		}
		return confirmed, err
	})
}

// A poll that made progress can immediately start the next blocking wait.
func (c *Center) run(ctx context.Context, interval time.Duration, onError func(error), poll func() (again bool, err error)) error {
	if interval <= 0 || c.gate == nil {
		return ErrInvalid
	}
	if !c.running.CompareAndSwap(false, true) {
		return ErrRunning
	}
	defer c.running.Store(false)
	for {
		again, err := poll()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if again {
			continue
		}
		if err != nil && onError != nil {
			onError(err)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
