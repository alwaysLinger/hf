package telemetry

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"runtime/pprof"
	"testing"
	"time"
)

func TestCPUProfile(t *testing.T) {
	var buf bytes.Buffer
	if err := CPUProfile(t.Context(), &buf, 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if n, err := io.Copy(io.Discard, z); err != nil || n == 0 {
		t.Fatal(n, err)
	}
	if err := CPUProfile(t.Context(), io.Discard, 31*time.Second); err == nil {
		t.Fatal("unbounded profile")
	}
	if err := pprof.StartCPUProfile(io.Discard); err != nil {
		t.Fatal(err)
	}
	defer pprof.StopCPUProfile()
	if err := CPUProfile(t.Context(), io.Discard, time.Second); err == nil {
		t.Fatal("interfered with an existing profiler")
	}
}

type brokenProfile struct{}

func (brokenProfile) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestCPUProfileCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	timer := time.AfterFunc(75*time.Millisecond, cancel)
	defer timer.Stop()
	if err := CPUProfile(ctx, io.Discard, 20*time.Second); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := CPUProfile(ctx, io.Discard, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := CPUProfile(t.Context(), brokenProfile{}, 50*time.Millisecond); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
}
