package configcenter

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCenter(t *testing.T) {
	var calls int
	var next = Snapshot{"v1", []byte("a")}
	offline := errors.New("source offline")
	var fail error
	c, err := New(SourceFunc(func(context.Context) (Snapshot, error) { return next, fail }), func(_ context.Context, s Snapshot) error {
		calls++
		if string(s.Data) == "deny" {
			return ErrInvalid
		}
		s.Data[0] = 'z'
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Current(); ok {
		t.Fatal("initial state")
	}
	attempt := func(change bool, want error, wantData string) {
		t.Helper()
		changed, err := c.Refresh(t.Context())
		if change != changed || !errors.Is(err, want) {
			t.Fatal(changed, err)
		}
		s, ok := c.Current()
		if !ok || string(s.Data) != wantData {
			t.Fatal(s)
		}
		s.Data[0] = '?'
	}
	attempt(true, nil, "a")
	attempt(false, nil, "a")
	next.Data[0] = 'b'
	attempt(false, ErrConflict, "a")
	next = Snapshot{"v2", []byte("deny")}
	attempt(false, ErrInvalid, "a")
	fail = offline
	attempt(false, offline, "a")
	fail = nil
	next.Data = []byte("accepted")
	attempt(true, nil, "accepted")
	next = Snapshot{"v1", []byte("a")}
	attempt(true, nil, "a")
	if calls != 4 {
		t.Fatal(calls)
	}
	t.Log("center: reject conflicting version, retain on fetch and apply errors, recover and allow rollback")
}

func TestResumeCancellation(t *testing.T) {
	ctx := t.Context()
	before, stopFetch := context.WithCancel(ctx)
	defer stopFetch()
	during, stopApply := context.WithTimeout(ctx, 3*time.Second)
	defer stopApply()
	version := "v1"
	src := SourceFunc(func(ctx context.Context) (Snapshot, error) {
		if ctx == before {
			stopFetch()
		}
		return Snapshot{version, []byte(version)}, nil
	})
	var active string
	c, err := NewWithHistory(src, func(ctx context.Context, s Snapshot) error {
		active = s.Version
		if ctx == during {
			// Cancellation races with a callback that already committed.
			go stopApply()
			<-ctx.Done()
		}
		return nil
	}, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"v1", "v2"} {
		version = v
		if changed, err := c.Refresh(ctx); err != nil || !changed {
			t.Fatal(v, changed, err)
		}
	}
	if err := c.Rollback(ctx, "v2", "v1"); err != nil {
		t.Fatal(err)
	}
	version = "v3"
	if err := c.Resume(before, "v1"); !errors.Is(err, context.Canceled) || !c.Pinned() || active != "v1" {
		t.Fatal("canceled before apply", err, c.Pinned(), active)
	}
	if err := c.Resume(during, "v1"); err != nil || c.Pinned() || active != "v3" || during.Err() != context.Canceled {
		t.Fatal("canceled after commit", err, c.Pinned(), active, during.Err())
	}
	if s, ok := c.Current(); !ok || s.Version != active {
		t.Fatal("snapshot diverged from application state", s, active)
	}
}

func TestSerializedRefresh(t *testing.T) {
	var calls atomic.Int32
	start := make(chan struct{})
	release := make(chan struct{})
	c, _ := New(SourceFunc(func(ctx context.Context) (Snapshot, error) {
		if calls.Add(1) == 1 {
			close(start)
			select {
			case <-release:
			case <-ctx.Done():
				return Snapshot{}, ctx.Err()
			}
		}
		return Snapshot{"v1", []byte("data")}, nil
	}), func(context.Context, Snapshot) error { return nil })
	var applied atomic.Int32
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			if changed, err := c.Refresh(t.Context()); err != nil {
				t.Error(err)
			} else if changed {
				applied.Add(1)
			}
			_, _ = c.Current()
		})
	}
	<-start
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Refresh(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(release)
	wg.Wait()
	if applied.Load() != 1 || calls.Load() != 24 {
		t.Fatal(applied.Load(), calls.Load())
	}
}

func TestLoop(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	attempt := 0
	applied := 0
	reported := 0
	pending := make(chan struct{})
	c, _ := New(SourceFunc(func(ctx context.Context) (Snapshot, error) {
		attempt++
		switch attempt {
		case 1:
			return Snapshot{}, ErrNotFound
		case 2:
			return Snapshot{"v1", []byte("a")}, nil
		default:
			close(pending)
			<-ctx.Done()
			return Snapshot{}, ctx.Err()
		}
	}), func(context.Context, Snapshot) error { applied++; return nil })
	result := make(chan error, 1)
	go func() {
		result <- c.Run(ctx, time.Millisecond, func(e error) {
			if !errors.Is(e, ErrNotFound) {
				t.Error(e)
			}
			reported++
		})
	}()
	select {
	case <-pending:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := c.Run(ctx, time.Second, nil); !errors.Is(err, ErrRunning) {
		t.Fatal(err)
	}
	cancel()
	if e := <-result; !errors.Is(e, context.Canceled) || attempt != 3 || applied != 1 || reported != 1 {
		t.Fatal(e, attempt, applied, reported)
	}
}
func TestInvalid(t *testing.T) {
	ctx := t.Context()
	var src SourceFunc
	if _, err := New(nil, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := src.Fetch(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := new(Center).Run(ctx, 0, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	for i, source := range []Source{
		Apollo{}, ZooKeeper{}, Etcd{}, Nacos{},
		Apollo{URL: "http://host", AppID: "..", Cluster: "x", Namespace: "x"},
		SourceFunc(func(context.Context) (Snapshot, error) { return Snapshot{Data: []byte("missing-version")}, nil }),
	} {
		c, _ := New(source, func(context.Context, Snapshot) error { return fmt.Errorf("unexpected apply") })
		if _, err := c.Refresh(ctx); !errors.Is(err, ErrInvalid) {
			t.Errorf("source %d: %v", i, err)
		}
	}
}
