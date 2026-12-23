package engine

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Reuse the test binary as a short-lived process to exercise the real SQL sink.
// READY is flushed only after the sink has committed and before the old ack.
func TestProcessTakeover(t *testing.T) {
	requireQueueIntegration(t)
	if os.Getenv("HGC_TAKEOVER_CHILD") == "1" {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		w := queueWorker(t, ctx)
		defer w.Store.Close()
		w.Lease = 750 * time.Millisecond
		event, err := w.claim(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err = w.Sink.Deliver(ctx, event); err != nil {
			t.Fatal(err)
		}
		fmt.Printf("READY %d\n", event.Seq)
		<-ctx.Done()
		t.Fatal("expected termination")
	}
	ctx, w := queueTest(t)
	seedQueue(t, ctx, w.Store, "crash")
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProcessTakeover$", "-test.timeout=12s")
	child.Env = append(os.Environ(), "HGC_TAKEOVER_CHILD=1")
	child.Stderr = os.Stderr
	pipe, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	}()
	line, err := bufio.NewReader(pipe).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "READY ") {
		t.Fatalf("child failed before commit %q: %v", line, err)
	}
	seq, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "READY ")), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	if err = child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if child.Wait() == nil {
		t.Fatal("expected forced exit")
	}
	checkQueueEvent(t, ctx, w.Store, seq, 1, false, 1)
	waitQueueExpiry(t, ctx, w.Store, seq)
	done, err := w.Once(ctx)
	if err != nil || !done {
		t.Fatalf("takeover %t %v", done, err)
	}
	checkQueueEvent(t, ctx, w.Store, seq, 2, true, 1)
	t.Logf("child=%s seq=%d attempts=2 deliveries=1 done=true", child.ProcessState, seq)
}
