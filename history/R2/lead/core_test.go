package lead

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mattn/go-sqlite3"
)

func openAt(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}
func fresh(t *testing.T) *Store {
	t.Helper()
	return openAt(t, filepath.Join(t.TempDir(), "leads.db"))
}
func both(t *testing.T, test func(*testing.T, *Store, Service)) {
	t.Helper()
	for _, arm := range []struct {
		name string
		wire func(*Store) Service
	}{
		{"manual", Manual}, {"generated", Generated},
	} {
		t.Run(arm.name, func(t *testing.T) {
			s := fresh(t)
			test(t, s, arm.wire(s))
		})
	}
}

// Summary is read in a single SQLite statement / snapshot.
type state struct{ leads, messages, pending, sent, attempts int }

func checkState(t *testing.T, s *Store, want state) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var got state
	err := s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM leads),
      (SELECT count(*) FROM outbox),(SELECT count(*) FROM outbox WHERE done=0),
      (SELECT count(*) FROM notifications),(SELECT coalesce(sum(attempts),0) FROM outbox)`).
		Scan(&got.leads, &got.messages, &got.pending, &got.sent, &got.attempts)
	if err != nil || got != want {
		t.Fatalf("state %+v, expected %+v, err=%v", got, want, err)
	}
	if n := s.db.Stats().InUse; n != 0 {
		t.Fatalf("%d connection(s) still checked out", n)
	}
}
func checkTrace(t *testing.T, events []string, want string) {
	t.Helper()
	got := strings.Join(events, " ")
	if got != want {
		t.Fatalf("trace=%q want=%q", got, want)
	}
	t.Log(got)
}
func TestSQLiteConfiguration(t *testing.T) {
	s := fresh(t)
	for _, p := range []struct{ key, want string }{
		{"journal_mode", "wal"}, {"synchronous", "1"}, {"foreign_keys", "1"}, {"busy_timeout", "5000"},
	} {
		var v string
		if err := s.db.QueryRow("PRAGMA " + p.key).Scan(&v); err != nil || v != p.want {
			t.Fatalf("%s=%s: %v", p.key, v, err)
		}
		t.Log(p.key, v)
	}
	var version string
	if err := s.db.QueryRow("SELECT sqlite_version()").Scan(&version); err != nil {
		t.Fatal(err)
	}
	t.Log("SQLite", version, "maxOpen", s.db.Stats().MaxOpenConnections)
}
func TestOrderAndIdempotency(t *testing.T) {
	both(t, func(t *testing.T, s *Store, svc Service) {
		var ev []string
		ctx := WithObserver(WithCache(t.Context(), s), func(name string) { ev = append(ev, name) })
		in := Input{Tenant: "A", ID: "1"}
		for _, tenant := range []string{"A", "B"} {
			for _, id := range []string{"1", ""} {
				s.Put(tenant, id, "cached")
			}
		}
		out, err := svc.Submit(ctx, in)
		if err != nil || out != (Output{"A", "1", true}) {
			t.Fatal(out, err)
		}
		checkTrace(t, ev, "intercept evict.item evict.list begin lead outbox commit return")
		for _, id := range []string{"1", ""} {
			if _, ok := s.Get("A", id); ok {
				t.Fatal("A cache retained")
			}
			if v, ok := s.Get("B", id); !ok || v != "cached" {
				t.Fatal("B cache evicted")
			}
		}
		checkState(t, s, state{1, 1, 1, 0, 0})
		ev = nil
		if out, err = svc.Submit(ctx, in); err != nil || out != (Output{"A", "1", false}) {
			t.Fatal(out, err)
		}
		checkTrace(t, ev, "intercept evict.item evict.list begin duplicate commit return")
		ev = nil
		if ok, err := s.ConsumeOne(ctx); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if ok, err := s.ConsumeOne(ctx); err != nil || ok {
			t.Fatal(ok, err)
		}
		checkTrace(t, ev, "claim deliver ack")
		checkState(t, s, state{1, 1, 0, 1, 1})
	})
}

func TestSecondWriteConstraintFailure(t *testing.T) {
	both(t, func(t *testing.T, s *Store, svc Service) {
		var ev []string
		ctx := WithObserver(WithCache(t.Context(), s), func(name string) { ev = append(ev, name) })
		out, err := svc.Submit(ctx, Input{"A", "2", true})
		var sqlErr sqlite3.Error
		if !errors.As(err, &sqlErr) || sqlErr.ExtendedCode != sqlite3.ErrConstraintCheck || out != (Output{}) {
			t.Fatal(out, err)
		}
		checkTrace(t, ev, "intercept evict.item evict.list begin lead rollback error")
		checkState(t, s, state{})
		if ok, err := s.ConsumeOne(ctx); err != nil || ok {
			t.Fatal(ok, err)
		}
	})
}

func TestInnerSuccessOuterRollback(t *testing.T) {
	both(t, func(t *testing.T, s *Store, svc Service) {
		var ev []string
		ctx := WithObserver(t.Context(), func(name string) { ev = append(ev, name) })
		stop := errors.New("abort outer")
		err := s.WithinTx(ctx, func(inner context.Context) error {
			if out, err := svc.Submit(inner, Input{"A", "3", false}); err != nil || !out.Created {
				return fmt.Errorf("inner write: %+v %v", out, err)
			}
			if _, err := s.ConsumeOne(inner); err == nil {
				return errors.New("consume inside uncommitted transaction accepted")
			}
			return stop
		})
		if !errors.Is(err, stop) {
			t.Fatal(err)
		}
		checkTrace(t, ev, "begin intercept savepoint lead outbox savepoint.release return rollback")
		checkState(t, s, state{})
	})
}
func TestInnerRollbackOuterCommit(t *testing.T) {
	both(t, func(t *testing.T, s *Store, svc Service) {
		var ev []string
		ctx := WithObserver(t.Context(), func(name string) { ev = append(ev, name) })
		err := s.WithinTx(ctx, func(inner context.Context) error {
			if _, err := svc.Submit(inner, Input{"A", "fail", true}); err == nil {
				return errors.New("constraint did not fail")
			}
			_, err := svc.Submit(inner, Input{"B", "ok", false})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		checkTrace(t, ev, "begin intercept savepoint lead savepoint.rollback savepoint.release error intercept savepoint lead outbox savepoint.release return commit")
		checkState(t, s, state{1, 1, 1, 0, 0})
	})
}

var evictionFailure = errors.New("list cache unavailable")

type brokenList struct{ *MemoryCache }

func (c brokenList) Evict(ctx context.Context, tenant, id string) error {
	if id == "" {
		return evictionFailure
	}
	return c.MemoryCache.Evict(ctx, tenant, id)
}
func TestSecondEvictionStopsCall(t *testing.T) {
	both(t, func(t *testing.T, s *Store, svc Service) {
		s.Put("A", "item", "first")
		s.Put("A", "", "second")
		var ev []string
		ctx := WithObserver(WithCache(t.Context(), brokenList{&s.MemoryCache}), func(name string) { ev = append(ev, name) })
		_, err := svc.Submit(ctx, Input{"A", "item", false})
		if !errors.Is(err, evictionFailure) {
			t.Fatal(err)
		}
		if _, ok := s.Get("A", "item"); ok {
			t.Fatal("first eviction undone")
		}
		if v, ok := s.Get("A", ""); !ok || v != "second" {
			t.Fatal("failed deletion lost original value")
		}
		checkTrace(t, ev, "intercept evict.item error")
		checkState(t, s, state{})
	})
}
func TestRawCoreBypassesEvictionButKeepsAtomicity(t *testing.T) {
	s := fresh(t)
	s.Put("A", "item", "stale")
	var ev []string
	ctx := WithObserver(WithCache(t.Context(), s), func(name string) { ev = append(ev, name) })
	_, err := NewCore(s).Submit(ctx, Input{"A", "item", true})
	if err == nil {
		t.Fatal("failed write accepted")
	}
	if v, _ := s.Get("A", "item"); v != "stale" {
		t.Fatal("unexpected decoration")
	}
	checkTrace(t, ev, "begin lead rollback")
	checkState(t, s, state{})
}
func TestBadInputBeforeCacheMutation(t *testing.T) {
	both(t, func(t *testing.T, s *Store, svc Service) {
		s.Put("A", "", "list")
		ctx := WithCache(t.Context(), s)
		for _, in := range []Input{{"", "id", false}, {"A", " ", false}, {"A", strings.Repeat("a", 129), false}, {"A", "", false}} {
			if _, err := svc.Submit(ctx, in); !errors.Is(err, ErrInvalid) {
				t.Fatalf("%+v: %v", in, err)
			}
		}
		if v, _ := s.Get("A", ""); v != "list" {
			t.Fatal("invalid input evicted list")
		}
		checkState(t, s, state{})
	})
}
func TestDeadlineWaitingForConnectionAndReuse(t *testing.T) {
	both(t, func(t *testing.T, s *Store, svc Service) {
		held, err := s.db.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		_, err = svc.Submit(ctx, Input{"A", "timeout", false})
		if e := held.Close(); e != nil {
			t.Fatal(e)
		}
		if !errors.Is(err, context.DeadlineExceeded) || s.db.Stats().WaitCount == 0 {
			t.Fatal(err, s.db.Stats())
		}
		checkState(t, s, state{})
		if out, err := svc.Submit(t.Context(), Input{"A", "retry", false}); err != nil || !out.Created {
			t.Fatal(out, err)
		}
		checkState(t, s, state{1, 1, 1, 0, 0})
	})
}

func TestPanicAfterFirstWriteRollsBack(t *testing.T) {
	both(t, func(t *testing.T, s *Store, svc Service) {
		var ev []string
		ctx := WithObserver(t.Context(), func(name string) {
			ev = append(ev, name)
			if name == "lead" {
				panic("halt")
			}
		})
		func() {
			defer func() {
				if recover() != "halt" {
					t.Fatal("panic not propagated")
				}
			}()
			_, _ = svc.Submit(ctx, Input{"A", "panic", false})
		}()
		checkTrace(t, ev, "intercept begin lead rollback panic")
		checkState(t, s, state{})
	})
}

func TestConcurrentTenantsAndCompetingConsumers(t *testing.T) {
	both(t, func(t *testing.T, s *Store, svc Service) {
		ctx, cancel := context.WithTimeout(WithCache(t.Context(), s), 10*time.Second)
		defer cancel()
		var created, delivered atomic.Int64
		var wg sync.WaitGroup
		const distinct = 16
		for i := range 8 * distinct {
			in := Input{Tenant: []string{"T1", "T2"}[i%2], ID: fmt.Sprint((i / 2) % distinct)}
			wg.Go(func() {
				out, err := svc.Submit(ctx, in)
				if err != nil || out.Tenant != in.Tenant || out.ID != in.ID {
					t.Errorf("%+v -> %+v %v", in, out, err)
					return
				}
				if out.Created {
					created.Add(1)
				}
			})
		}
		wg.Wait()
		const expected = 2 * distinct
		if created.Load() != expected {
			t.Fatal(created.Load())
		}
		checkState(t, s, state{expected, expected, expected, 0, 0})
		var path string
		if err := s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
			t.Fatal(err)
		}
		sibling := openAt(t, path)
		for _, worker := range []*Store{s, sibling, s, sibling} {
			wg.Go(func() {
				for {
					ok, err := worker.ConsumeOne(ctx)
					if err != nil {
						t.Error(err)
						return
					}
					if !ok {
						return
					}
					delivered.Add(1)
				}
			})
		}
		wg.Wait()
		if delivered.Load() != expected {
			t.Fatal(delivered.Load())
		}
		checkState(t, s, state{expected, expected, 0, expected, expected})
		for _, tenant := range []string{"T1", "T2"} {
			var n int
			if err := s.db.QueryRow("SELECT count(*) FROM notifications WHERE tenant=?", tenant).Scan(&n); err != nil || n != distinct {
				t.Fatal(n, err)
			}
		}
		t.Log("128 submissions, 32 tenant/id pairs, 4 consumers on 2 handles, 32 notifications")
	})
}

func TestRejectCrossStoreNesting(t *testing.T) {
	outer, other := fresh(t), fresh(t)
	err := outer.WithinTx(t.Context(), func(ctx context.Context) error {
		_, e := Generated(other).Submit(ctx, Input{"tenant", "id", false})
		return e
	})
	if err == nil || !strings.Contains(err.Error(), "cross-store") {
		t.Fatal(err)
	}
	checkState(t, outer, state{})
	checkState(t, other, state{})
}

func TestCancelAfterFirstWrite(t *testing.T) {
	both(t, func(t *testing.T, s *Store, svc Service) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var ev []string
		ctx = WithObserver(ctx, func(evt string) {
			ev = append(ev, evt)
			if evt == "lead" {
				cancel()
			}
		})
		_, err := svc.Submit(ctx, Input{"A", "cancel", false})
		if err == nil || !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatal(err, ctx.Err())
		}
		checkTrace(t, ev, "intercept begin lead rollback error")
		checkState(t, s, state{})
		if out, e := svc.Submit(t.Context(), Input{"A", "cancel", false}); e != nil || !out.Created {
			t.Fatal(out, e)
		}
		checkState(t, s, state{1, 1, 1, 0, 0})
	})
}
