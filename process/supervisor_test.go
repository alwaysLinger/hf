package process

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestChild(t *testing.T) {
	marker := os.Getenv("HF_TEST_PROCESS_MARKER")
	if marker == "" {
		return
	}
	switch os.Getenv("HF_TEST_PROCESS_MODE") {
	case "fail":
		os.Exit(7)
	case "restart":
		if _, e := os.Stat(marker); os.IsNotExist(e) {
			if os.WriteFile(marker, []byte("1"), 0600) != nil {
				os.Exit(9)
			}
			os.Exit(8)
		}
		os.Exit(0)
	case "hang":
		signal.Ignore(syscall.SIGTERM)
		if os.WriteFile(marker, []byte("1"), 0600) != nil {
			os.Exit(9)
		}
		for {
			time.Sleep(time.Second)
		}
	}
}
func config(mode, marker string) Config {
	return Config{Path: os.Args[0], Args: []string{"-test.run=^TestChild$"}, Env: append(os.Environ(), "HF_TEST_PROCESS_MODE="+mode, "HF_TEST_PROCESS_MARKER="+marker, "GORACE=atexit_sleep_ms=0"), MaxRestarts: 1, Delay: time.Millisecond, Grace: 100 * time.Millisecond}
}
func TestRestartBudget(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "mark")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, mode := range []string{"restart", "fail"} {
		r, e := Run(ctx, config(mode, marker))
		if (e == nil) != (mode == "restart") || r.Restarts != 1 || r.Starts != 2 {
			t.Fatal(mode, r, e)
		}
	}
}
func TestEscalation(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "mark")
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, e := os.Stat(marker); e == nil {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	report, err := Run(ctx, config("hang", marker))
	if !errors.Is(err, context.Canceled) || report.Starts != 1 || !report.Forced {
		t.Fatal(report, err)
	}
}
