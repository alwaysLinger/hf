package telemetry

import (
	"context"
	"errors"
	"io"
	"runtime/pprof"
	"time"
)

// CPUProfile writes a process-wide Go CPU profile to an application-owned
// local destination. No HTTP handler or external upload is installed.
// The caller must provide a responsive writer. Only one profiler may run.
func CPUProfile(ctx context.Context, dst io.Writer, duration time.Duration) error {
	if dst == nil || duration <= 0 || duration > 30*time.Second {
		return errors.New("telemetry: invalid CPU profile options")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	out := &profileWriter{dst: dst}
	if err := pprof.StartCPUProfile(out); err != nil {
		return err
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
	pprof.StopCPUProfile()
	return errors.Join(ctx.Err(), out.err)
}

type profileWriter struct {
	dst io.Writer
	err error
}

func (w *profileWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.dst.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	w.err = err
	return n, err
}
