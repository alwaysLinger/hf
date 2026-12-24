package watcher

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/process"
)

func TestChild(t *testing.T) {
	p := os.Getenv("HF_TEST_WATCH_LOG")
	if p == "" {
		return
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	defer signal.Stop(term)
	f.WriteString("start ")
	select {
	case <-term:
	case <-time.After(12 * time.Second):
		t.Fatal("no termination signal")
	}
	time.Sleep(30 * time.Millisecond)
	f.WriteString("drained ")
}

func TestReload(t *testing.T) {
	dir := t.TempDir()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "run.log")
	change := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(s string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			b, _ := os.ReadFile(log)
			if string(b) == s {
				return
			}
			if !strings.HasPrefix(s, string(b)) || time.Now().After(deadline) {
				t.Fatalf("want %q got %q", s, b)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	cfg := Config{Root: dir, Interval: 15 * time.Millisecond, Debounce: 80 * time.Millisecond, Child: process.Config{Path: bin, Args: []string{"-test.run=^TestChild$"}, Env: append(os.Environ(), "HF_TEST_WATCH_LOG="+log, "GORACE=atexit_sleep_ms=0"), Grace: 3 * time.Second}}
	go func() { done <- Run(ctx, cfg) }()
	wait("start ")
	change("routes.gen.go", "generated")
	time.Sleep(180 * time.Millisecond)
	wait("start ")
	change("app.go", "a")
	change("app.go", "b")
	wait("start drained start ")
	if err := os.Remove(filepath.Join(dir, "app.go")); err != nil {
		t.Fatal(err)
	}
	wait("start drained start drained start ")
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	wait("start drained start drained start drained ")
}

func TestInvalidChild(t *testing.T) {
	c := Config{Interval: time.Second, Debounce: time.Second, Root: t.TempDir(), Child: process.Config{Path: "invalid", Grace: -time.Second}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := Run(ctx, c); err == nil || ctx.Err() != nil {
		t.Fatal(err)
	}
}
