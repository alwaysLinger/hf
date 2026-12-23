// Package process supervises a direct child, forwarding graceful shutdown and
// reaping it before any restart. It does not supervise grandchildren.
package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

type Config struct {
	Path           string
	Args           []string
	Env            []string // nil inherits the parent environment
	Stdout, Stderr *os.File
	MaxRestarts    int
	Delay, Grace   time.Duration
}
type Report struct {
	Starts, Restarts int
	Forced           bool
}

// Run returns on clean child exit, cancellation, or exhaustion of the restart
// budget. A successful shutdown request returns ctx.Err(). Malformed commands
// that cannot start are not retried. No shell is invoked.
func Run(ctx context.Context, c Config) (Report, error) {
	var report Report
	if c.Path == "" || c.MaxRestarts < 0 || c.Delay < 0 || c.Grace < 0 {
		return report, errors.New("process: invalid configuration")
	}
	if c.Delay == 0 {
		c.Delay = 250 * time.Millisecond
	}
	if c.Grace == 0 {
		c.Grace = 5 * time.Second
	}
	for {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		cmd := exec.Command(c.Path, c.Args...)
		cmd.Env = c.Env
		if c.Stdout != nil {
			cmd.Stdout = c.Stdout
		}
		if c.Stderr != nil {
			cmd.Stderr = c.Stderr
		}
		// Direct file descriptors avoid unbounded copy goroutines during shutdown.
		if err := cmd.Start(); err != nil {
			return report, err
		}
		report.Starts++
		report.Restarts = report.Starts - 1
		exited := make(chan error, 1)
		go func() { exited <- cmd.Wait() }()
		select {
		case <-ctx.Done():
			_ = cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-exited:
			case <-time.After(c.Grace):
				report.Forced = cmd.Process.Kill() == nil
				<-exited
			}
			return report, ctx.Err()
		case err := <-exited:
			if err == nil {
				return report, nil
			}
			if report.Restarts >= c.MaxRestarts {
				return report, fmt.Errorf("process: %d starts: %w", report.Starts, err)
			}
		}
		select {
		case <-ctx.Done():
			return report, ctx.Err()
		case <-time.After(c.Delay):
		}
	}
}
