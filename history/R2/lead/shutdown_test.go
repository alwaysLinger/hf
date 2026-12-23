//go:build unix

package lead

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// This process is a test-only polling host for ConsumeOne. Shutdown behavior
// of the separate GoFrame HTTP host is not inferred from this test.
func TestSIGTERMDrainsCurrentItemAndStopsPolling(t *testing.T) {
	if os.Getenv("HF2_SHUTDOWN_CHILD") == "worker" {
		s := openAt(t, os.Getenv("HF2_SHUTDOWN_DB"))
		root, stop := signal.NotifyContext(t.Context(), syscall.SIGTERM)
		defer stop()
		phase := os.Getenv("HF2_SHUTDOWN_PHASE")
		terminate := func() {
			if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			select {
			case <-root.Done():
			case <-time.After(2 * time.Second):
				t.Fatal("signal was not handled")
			}
		}
		for root.Err() == nil {
			// Cancellation stops admission. A separate, bounded context lets
			// an in-flight task finish its delivery and acknowledgement.
			current, cancel := context.WithTimeout(context.WithoutCancel(root), 3*time.Second)
			ok, err := s.ConsumeOne(WithObserver(current, func(event string) {
				if event == phase {
					terminate()
				}
			}))
			cancel()
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				if phase != "idle" {
					t.Fatal("expected a pending job")
				}
				terminate()
			}
		}
		fmt.Println("stopped at", phase)
		return
	}
	for _, phase := range []string{"idle", "claim", "deliver"} {
		t.Run(phase, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "drain.db")
			s := openAt(t, path)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if phase != "idle" {
				svc := Generated(s)
				for _, id := range []string{"first", "second"} {
					if _, err := svc.Submit(ctx, Input{"A", id, false}); err != nil {
						t.Fatal(err)
					}
				}
			}
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSIGTERMDrainsCurrentItemAndStopsPolling$")
			// Avoid the race runtime's optional one-second exit sleep in this
			// child. The detector remains enabled when the parent uses -race.
			cmd.Env = append(os.Environ(), "HF2_SHUTDOWN_CHILD=worker", "HF2_SHUTDOWN_DB="+path, "HF2_SHUTDOWN_PHASE="+phase, "GORACE=atexit_sleep_ms=0")
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "stopped at "+phase) {
				t.Fatalf("worker error %v: %s", err, out)
			}
			if phase == "idle" {
				checkState(t, s, state{})
				t.Log("SIGTERM after empty poll, no rows")
				return
			}
			checkState(t, s, state{2, 2, 1, 1, 1})
			if ok, e := s.ConsumeOne(ctx); e != nil || !ok {
				t.Fatal(ok, e)
			}
			checkState(t, s, state{2, 2, 0, 2, 2})
			t.Logf("SIGTERM at %s: first item acknowledged, second left for the next host", phase)
		})
	}
}
