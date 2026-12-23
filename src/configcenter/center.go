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
	ErrConflict  = errors.New("configcenter: inconsistent data for same version")
	ErrRunning   = errors.New("configcenter: poll loop already running")
	errUnchanged = errors.New("configcenter: not modified")
)

type Center struct {
	source  Source
	apply   func(context.Context, Snapshot) error
	current atomic.Pointer[Snapshot]
	running atomic.Bool
	gate    chan struct{}
}

// New requires an apply callback. Validate first and replace atomically. On
// error, the callback must leave its own state intact. It may call Current,
// but it must not call Refresh or Run on the same center.
func New(source Source, apply func(context.Context, Snapshot) error) (*Center, error) {
	if source == nil || apply == nil {
		return nil, ErrInvalid
	}
	return &Center{source: source, apply: apply, gate: make(chan struct{}, 1)}, nil
}

// Current returns a copy. It remains available while a refresh is in progress.
func (c *Center) Current() (Snapshot, bool) {
	s := c.current.Load()
	if s == nil {
		return Snapshot{}, false
	}
	return s.clone(), true
}

// Refresh serializes fetch and apply. A version becomes visible only after a
// successful callback. Versions are opaque, so rollback to a past release is allowed.
func (c *Center) Refresh(ctx context.Context) (bool, error) {
	if c.gate == nil {
		return false, ErrInvalid
	}
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case c.gate <- struct{}{}:
	}
	defer func() { <-c.gate }()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	old := c.current.Load()
	var next Snapshot
	var err error
	if a, ok := c.source.(interface {
		fetchAfter(context.Context, string) (Snapshot, error)
	}); ok && old != nil {
		next, err = a.fetchAfter(ctx, old.Version)
	} else {
		next, err = c.source.Fetch(ctx)
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if errors.Is(err, errUnchanged) && old != nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if next.Version == "" {
		return false, ErrInvalid
	}
	if old != nil && next.Version == old.Version {
		if !bytes.Equal(next.Data, old.Data) {
			return false, ErrConflict
		}
		return false, nil
	}
	next = next.clone()
	if err = c.apply(ctx, next.clone()); err != nil {
		return false, err
	}
	c.current.Store(&next)
	return true, nil
}

// Run refreshes immediately and waits interval after each attempt. A failed
// refresh reports to onError if supplied and retries without discarding Current.
func (c *Center) Run(ctx context.Context, interval time.Duration, onError func(error)) error {
	if interval <= 0 || c.gate == nil {
		return ErrInvalid
	}
	if !c.running.CompareAndSwap(false, true) {
		return ErrRunning
	}
	defer c.running.Store(false)
	for {
		_, err := c.Refresh(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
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
