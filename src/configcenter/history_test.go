package configcenter

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHistory(t *testing.T) {
	ctx := t.Context()
	var next Snapshot
	var count int
	var applyErr, fetchErr error
	src := SourceFunc(func(context.Context) (Snapshot, error) { count++; return next, fetchErr })
	c, err := NewWithHistory(src, func(_ context.Context, s Snapshot) error {
		s.Data[0] = 'x'
		return applyErr
	}, 3)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want bool, versions ...string) {
		t.Helper()
		if !slices.Equal(versions, c.Versions()) || c.Pinned() != want {
			t.Fatal(c.Versions(), c.Pinned())
		}
		s, ok := c.Current()
		if !ok || s.Version != versions[0] || string(s.Data) != s.Version {
			t.Fatal(s, ok)
		}
		s.Data[0] = '!'
		c.Versions()[0] = "!"
	}
	push := func(id, body string, want error) {
		t.Helper()
		next = Snapshot{id, []byte(body)}
		changed, err := c.Refresh(ctx)
		if !errors.Is(err, want) || changed != (want == nil) {
			t.Fatalf("refresh %v: %v %v", id, changed, err)
		}
	}
	for _, id := range []string{"a", "b", "c", "d"} {
		push(id, id, nil)
	}
	next.Data[0] = 'z'
	check(false, "d", "c", "b")
	push("b", "different", ErrConflict)
	check(false, "d", "c", "b")
	if !errors.Is(c.Rollback(ctx, "d", "a"), ErrNotFound) || !errors.Is(c.Rollback(ctx, "c", "b"), ErrConflict) || !errors.Is(c.Resume(ctx, "d"), ErrConflict) {
		t.Fatal("missing version or stale guard")
	}
	applyErr = errors.New("rejected")
	if !errors.Is(c.Rollback(ctx, "d", "b"), applyErr) {
		t.Fatal("rejected rollback")
	}
	check(false, "d", "c", "b")
	applyErr = nil
	if err := c.Rollback(ctx, "d", "b"); err != nil {
		t.Fatal(err)
	}
	check(true, "b", "d", "c")
	before := count
	if changed, err := c.Refresh(ctx); err != nil || changed || count != before {
		t.Fatal("fetched while pinned", err)
	}
	if !errors.Is(c.Resume(ctx, "d"), ErrConflict) || count != before {
		t.Fatal("stale resume")
	}
	if !errors.Is(c.Resume(ctx, "b"), ErrConflict) {
		t.Fatal("inconsistent pinned data")
	}
	fetchErr = ErrNotFound
	if !errors.Is(c.Resume(ctx, "b"), fetchErr) {
		t.Fatal("source deleted")
	}
	check(true, "b", "d", "c")
	fetchErr = nil
	next = Snapshot{"c", []byte("c")}
	if err := c.Resume(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	check(false, "c", "b", "d")
	if err := c.Rollback(ctx, "c", "d"); err != nil {
		t.Fatal(err)
	}
	next = Snapshot{"d", []byte("d")}
	applyErr = ErrInvalid
	if err := c.Resume(ctx, "d"); err != nil {
		t.Fatal("unchanged source must not apply again", err)
	}
	check(false, "d", "c", "b")
	t.Log("bounded history: eviction, stale versions, rejected rollback, pin, revalidation, resume")
}

func TestHistoryLimits(t *testing.T) {
	for _, n := range []int{-1, 0, 1, 65} {
		if _, e := NewWithHistory(File{}, func(context.Context, Snapshot) error { return nil }, n); e != ErrInvalid {
			t.Fatal(n)
		}
	}
	var next Snapshot
	c, _ := NewWithHistory(SourceFunc(func(context.Context) (Snapshot, error) { return next, nil }), func(context.Context, Snapshot) error { t.Fatal("unexpected apply"); return nil }, 2)
	for _, next = range []Snapshot{{"x", make([]byte, maxResponse+1)}, {string(make([]byte, 4097)), nil}} {
		if _, err := c.Refresh(t.Context()); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	if len(c.Versions()) != 0 || c.Pinned() {
		t.Fatal("unexpected history")
	}
}

func TestHistoryConcurrent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var version atomic.Value
	src := SourceFunc(func(context.Context) (Snapshot, error) {
		s := version.Load().(string)
		return Snapshot{s, []byte(s)}, nil
	})
	var current *Center
	var blocked atomic.Bool
	busy := make(chan struct{})
	release := make(chan struct{})
	current, _ = NewWithHistory(src, func(context.Context, Snapshot) error {
		if blocked.Load() {
			close(busy)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}, 3)
	for _, v := range []string{"v1", "v2"} {
		version.Store(v)
		if _, err := current.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
	}
	blocked.Store(true)
	done := make(chan error, 1)
	go func() { done <- current.Rollback(ctx, "v2", "v1") }()
	select {
	case <-busy:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if s, _ := current.Current(); s.Version != "v2" || current.Pinned() {
		t.Fatal("published before commit")
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if err := current.Rollback(cancelled, "v2", "v1"); err != context.Canceled {
		t.Fatal(err)
	}
	version.Store("v3")
	blocked.Store(false)
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			_ = current.Versions()
			if err := current.Resume(ctx, "v1"); err == nil {
				wins.Add(1)
			} else if !errors.Is(err, ErrConflict) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 || current.Pinned() || !slices.Equal(current.Versions(), []string{"v3", "v1", "v2"}) {
		t.Fatal(wins.Load(), current.Versions())
	}
	t.Log("16 concurrent resumes, one commit; reads available during rollback")
}

func TestFilePolling(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	f := File{Path: path}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := f.Fetch(ctx); err != ErrNotFound {
		t.Fatal(err)
	}
	applied := make(chan string, 4)
	c, _ := NewWithHistory(f, func(ctx context.Context, s Snapshot) error {
		if string(s.Data) == "bad" {
			return ErrInvalid
		}
		applied <- string(s.Data)
		return nil
	}, 2)
	fail := make(chan struct{}, 1)
	done := make(chan error, 1)
	write := func(v string) {
		t.Helper()
		if err := WriteFile(path, []byte(v)); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(want string) {
		t.Helper()
		select {
		case got := <-applied:
			if got != want {
				t.Fatal(got, want)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	write("v1")
	go func() {
		done <- c.Run(ctx, time.Millisecond, func(err error) {
			if !errors.Is(err, ErrInvalid) {
				t.Error(err)
			}
			select {
			case fail <- struct{}{}:
			default:
			}
		})
	}()
	wait("v1")
	write("bad")
	select {
	case <-fail:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if s, _ := c.Current(); string(s.Data) != "v1" {
		t.Fatal(s)
	}
	write("v2")
	wait("v2")
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatal(err)
	}
	if _, err := f.Fetch(ctx); err != context.Canceled {
		t.Fatal(err)
	}
	vs := c.Versions()
	if len(vs) != 2 || vs[0] == vs[1] {
		t.Fatal(vs)
	}
	if err := WriteFile(path, make([]byte, maxResponse+1)); err != ErrInvalid {
		t.Fatal(err)
	}
	if err := WriteFile(filepath.Dir(path), []byte("abc")); err != ErrInvalid {
		t.Fatal(err)
	}
	if s, err := f.Fetch(t.Context()); err != nil || string(s.Data) != "v2" || s.Version != vs[0] {
		t.Fatal(s, err)
	}
	t.Log("file poll: v1 -> invalid retained v1 -> v2; cancellation joined")
}

func TestFileAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	f := File{Path: path}
	a := bytes.Repeat([]byte("a"), 8192)
	b := bytes.Repeat([]byte("b"), 4096)
	if err := WriteFile(path, a); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for _, v := range [][]byte{a, b} {
		group.Go(func() {
			for range 5 {
				if err := WriteFile(path, v); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	for range 50 {
		s, err := f.Fetch(t.Context())
		if err != nil || !bytes.Equal(s.Data, a) && !bytes.Equal(s.Data, b) {
			t.Fatal("partial or missing snapshot", err)
		}
	}
	group.Wait()
	if names, err := os.ReadDir(filepath.Dir(path)); err != nil || len(names) != 1 {
		t.Fatal(names, err)
	}
	if err := os.Truncate(path, maxResponse+1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Fetch(t.Context()); err != ErrInvalid {
		t.Fatal(err)
	}
}
