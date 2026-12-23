package lead

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Re-execute only this test in an isolated child. Kill the child without
// standard DB cleanup in a precisely observed window. Never signal the parent.
func TestCrashRecovery(t *testing.T) {
	if os.Getenv("HF2_LEAD_CHILD") == "crash-helper" {
		s := openAt(t, os.Getenv("HF2_LEAD_FILE"))
		at := os.Getenv("HF2_LEAD_STAGE")
		ctx := WithObserver(WithCache(t.Context(), s), func(evt string) {
			if evt == at {
				fmt.Println("stopping at", evt)
				p, err := os.FindProcess(os.Getpid())
				if err != nil {
					t.Fatal(err)
				}
				if err = p.Kill(); err != nil {
					t.Fatal(err)
				}
			}
		})
		wire := Manual
		if os.Getenv("HF2_LEAD_MODE") == "generated" {
			wire = Generated
		}
		if _, err := wire(s).Submit(ctx, Input{"A", "crash", false}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ConsumeOne(ctx); err != nil {
			t.Fatal(err)
		}
		t.Fatal("stop window not reached")
	}
	for _, mode := range []string{"manual", "generated"} {
		for _, at := range []string{"lead", "commit", "claim", "deliver"} {
			t.Run(mode+"/"+at, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "recover.db")
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCrashRecovery$")
				cmd.Env = append(os.Environ(), "HF2_LEAD_CHILD=crash-helper", "HF2_LEAD_FILE="+path, "HF2_LEAD_STAGE="+at, "HF2_LEAD_MODE="+mode)
				out, err := cmd.CombinedOutput()
				var exit *exec.ExitError
				if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != -1 || !strings.Contains(string(out), "stopping at "+at) {
					t.Fatalf("child did not terminate at %s: %v %s", at, err, out)
				}
				s := openAt(t, path)
				switch at {
				case "lead":
					checkState(t, s, state{})
					if ok, e := s.ConsumeOne(ctx); ok || e != nil {
						t.Fatal(ok, e)
					}
					t.Log("killed before commit, zero durable rows")
					return
				case "commit":
					checkState(t, s, state{1, 1, 1, 0, 0})
				case "claim":
					checkState(t, s, state{1, 1, 1, 0, 1})
				case "deliver":
					checkState(t, s, state{1, 1, 1, 1, 1})
				}
				wantAttempts := 1
				var original int64
				if at == "deliver" {
					if err := s.db.QueryRow("SELECT delivered_us FROM notifications").Scan(&original); err != nil {
						t.Fatal(err)
					}
				}
				if at == "claim" || at == "deliver" {
					var until int64
					if e := s.db.QueryRow("SELECT lease_us FROM outbox").Scan(&until); e != nil {
						t.Fatal(e)
					}
					// Move only the worker's injectable clock. Compare both sides
					// of the exact lease boundary without a flaky 5s sleep.
					s.now = func() time.Time { return time.UnixMicro(until - 1) }
					if ok, e := s.ConsumeOne(ctx); ok || e != nil {
						t.Fatal("reclaimed too early", ok, e)
					}
					s.now = func() time.Time { return time.UnixMicro(until) }
					wantAttempts++
				}
				if ok, e := s.ConsumeOne(ctx); !ok || e != nil {
					t.Fatal(ok, e)
				}
				if ok, e := s.ConsumeOne(ctx); ok || e != nil {
					t.Fatal(ok, e)
				}
				checkState(t, s, state{1, 1, 0, 1, wantAttempts})
				if at == "deliver" {
					var final int64
					if e := s.db.QueryRow("SELECT delivered_us FROM notifications").Scan(&final); e != nil || final != original {
						t.Fatal(original, final, e)
					}
				}
				t.Logf("killed at %s; recovered with %d claims, one durable notification", at, wantAttempts)
			})
		}
	}
}

func TestReclaimedLeaseRejectsStaleAck(t *testing.T) {
	s := fresh(t)
	ctx := t.Context()
	now := time.Unix(100, 0)
	s.now = func() time.Time { return now }
	if _, err := Manual(s).Submit(ctx, Input{"A", "lease", false}); err != nil {
		t.Fatal(err)
	}
	old, err := s.claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(lease)
	newer, err := s.claim(ctx)
	if err != nil || newer.attempt != old.attempt+1 {
		t.Fatal(newer, err)
	}
	if err = s.send(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err = s.ack(ctx, old); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale ack: %v", err)
	}
	checkState(t, s, state{1, 1, 1, 1, 2})
	if err = s.send(ctx, newer); err != nil {
		t.Fatal(err)
	}
	if err = s.ack(ctx, newer); err != nil {
		t.Fatal(err)
	}
	checkState(t, s, state{1, 1, 0, 1, 2})
}

func TestDownstreamWriteFailureRetriedAtExpiry(t *testing.T) {
	both(t, func(t *testing.T, s *Store, svc Service) {
		ctx := t.Context()
		now := time.Unix(200, 0)
		s.now = func() time.Time { return now }
		if _, e := svc.Submit(ctx, Input{"A", "retry", false}); e != nil {
			t.Fatal(e)
		}
		_, e := s.db.Exec(`CREATE TRIGGER sink_down BEFORE INSERT ON notifications BEGIN SELECT RAISE(ABORT,'sink unavailable'); END`)
		if e != nil {
			t.Fatal(e)
		}
		if ok, err := s.ConsumeOne(ctx); !ok || err == nil || !strings.Contains(err.Error(), "sink unavailable") {
			t.Fatal(ok, err)
		}
		checkState(t, s, state{1, 1, 1, 0, 1})
		if _, e = s.db.Exec("DROP TRIGGER sink_down"); e != nil {
			t.Fatal(e)
		}
		if ok, err := s.ConsumeOne(ctx); ok || err != nil {
			t.Fatal(ok, err)
		}
		now = now.Add(lease)
		if ok, err := s.ConsumeOne(ctx); !ok || err != nil {
			t.Fatal(ok, err)
		}
		checkState(t, s, state{1, 1, 0, 1, 2})
	})
}

func TestDeadlineBetweenClaimAndDelivery(t *testing.T) {
	both(t, func(t *testing.T, s *Store, svc Service) {
		ctx := t.Context()
		now := time.Unix(300, 0)
		s.now = func() time.Time { return now }
		if _, err := svc.Submit(ctx, Input{"T", "slow", false}); err != nil {
			t.Fatal(err)
		}
		// Wait for a genuine deadline at the boundary before the local sink.
		ctx2, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		paused := WithObserver(ctx2, func(evt string) {
			if evt == "claim" {
				<-ctx2.Done()
			}
		})
		if ok, err := s.ConsumeOne(paused); !ok || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(ok, err)
		}
		checkState(t, s, state{1, 1, 1, 0, 1})
		now = now.Add(lease)
		if ok, err := s.ConsumeOne(ctx); !ok || err != nil {
			t.Fatal(ok, err)
		}
		checkState(t, s, state{1, 1, 0, 1, 2})
	})
}

// These are local entry fixtures, not network brokers or a cron daemon.
func TestLocalQueueAndTimerInvokeDecoratedService(t *testing.T) {
	both(t, func(t *testing.T, s *Store, svc Service) {
		var ev []string
		ctx, cancel := context.WithTimeout(WithCache(t.Context(), s), time.Second)
		defer cancel()
		ctx = WithObserver(ctx, func(name string) { ev = append(ev, name) })
		inbox := make(chan []byte, 1)
		inbox <- []byte(`{"tenant":"q","id":"42"}`)
		var in Input
		if err := json.Unmarshal(<-inbox, &in); err != nil {
			t.Fatal(err)
		}
		if out, err := svc.Submit(ctx, in); err != nil || !out.Created {
			t.Fatal(out, err)
		}
		checkTrace(t, ev, "intercept evict.item evict.list begin lead outbox commit return")
		ev = nil
		timer := time.NewTimer(time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
			if out, err := svc.Submit(ctx, Input{"timer", "42", false}); err != nil || !out.Created {
				t.Fatal(out, err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		checkTrace(t, ev, "intercept evict.item evict.list begin lead outbox commit return")
		checkState(t, s, state{2, 2, 2, 0, 0})
	})
}
