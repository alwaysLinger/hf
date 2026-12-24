// Package watcher restarts a development process after source changes.
package watcher

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/huangdijia/hyperf-go/src/process"
)

type Config struct {
	Root               string
	Interval, Debounce time.Duration
	Child              process.Config
}

type files map[string][32]byte

func snapshot(root string) (files, error) {
	out := files{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path != root && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "archive" || name == "wired") {
				return fs.SkipDir
			}
			return nil
		}
		if path == root {
			return errors.New("watcher: root must be a directory")
		}
		if !d.Type().IsRegular() || strings.HasSuffix(name, ".gen.go") || strings.HasSuffix(name, ".pb.go") {
			return nil
		}
		switch filepath.Ext(name) {
		case ".go", ".mod", ".sum", ".tmpl", ".tpl", ".html", ".env", ".yaml", ".yml", ".toml":
		default:
			return nil
		}
		f, err := os.Open(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if _, err = io.Copy(h, f); err != nil {
			return err
		}
		out[path] = [32]byte(h.Sum(nil))
		return nil
	})
	return out, err
}

// Run coalesces bursts, reaps the previous direct child, then starts the next.
// The child runs in the caller's working directory. No shell is added. A
// build failure waits for a source edit instead of looping on the broken build.
func Run(ctx context.Context, c Config) error {
	if c.Interval <= 0 || c.Debounce <= 0 || c.Child.Path == "" || c.Child.MaxRestarts != 0 || c.Child.Grace < 0 || c.Child.Delay < 0 {
		return errors.New("watcher: positive intervals and one child without automatic restarts required")
	}
	last, err := snapshot(c.Root)
	if err != nil {
		return err
	}
	ticker := time.NewTicker(c.Interval)
	defer ticker.Stop()
	var dirty time.Time
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		child, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			_, err := process.Run(child, c.Child)
			done <- err
		}()
		stop := func() {
			cancel()
			if done != nil {
				<-done
			}
		}
	active:
		for {
			select {
			case <-ctx.Done():
				stop()
				return ctx.Err()
			case err := <-done:
				done = nil
				if err != nil && ctx.Err() == nil && c.Child.Stderr != nil {
					fmt.Fprintf(c.Child.Stderr, "watcher: %v (waiting for edit)\n", err)
				}
			case <-ticker.C:
				current, err := snapshot(c.Root)
				if err != nil {
					stop()
					return err
				}
				if !maps.Equal(last, current) {
					last = current
					dirty = time.Now()
					continue
				}
				if !dirty.IsZero() && time.Since(dirty) >= c.Debounce {
					dirty = time.Time{}
					stop()
					break active
				}
			}
		}
	}
}
