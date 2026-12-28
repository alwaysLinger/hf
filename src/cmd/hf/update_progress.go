package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

type updateProgress struct {
	out io.Writer
	tty bool
}

func newUpdateProgress() updateProgress {
	info, err := os.Stderr.Stat()
	tty := err == nil && info.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb" && os.Getenv("CI") == ""
	return updateProgress{out: os.Stderr, tty: tty}
}

func (p updateProgress) step(n int, label string) {
	if p.out != nil {
		fmt.Fprintf(p.out, "[%d/5] %s\n", n, label)
	}
}

// go install -v sends module downloads and package paths to stderr. They
// can interleave and cache hits may print nothing. Never forward diagnostics
// (which can contain credentials) or guess a percentage.
type buildProgress struct {
	mu       sync.Mutex
	partial  []byte
	dropping bool
	download string
	packages int
}

func (b *buildProgress) Write(data []byte) (int, error) {
	n := len(data)
	b.mu.Lock()
	defer b.mu.Unlock()
	for len(data) > 0 {
		chunk, rest, complete := bytes.Cut(data, []byte{'\n'})
		data = rest
		b.dropping = b.dropping || len(b.partial)+len(chunk) > 512
		if !b.dropping {
			b.partial = append(b.partial, chunk...)
		}
		if !complete {
			break
		}
		if !b.dropping {
			line := strings.TrimSuffix(string(b.partial), "\r")
			if name, ok := strings.CutPrefix(line, "go: downloading "); ok {
				path, v, _ := strings.Cut(name, " ")
				if module.CheckPath(path) == nil && semver.IsValid(v) {
					b.download = path
				}
			} else if module.CheckImportPath(line) == nil {
				b.download = ""
				b.packages++
			}
		}
		b.partial = b.partial[:0]
		b.dropping = false
	}
	return n, nil
}

func (b *buildProgress) line(elapsed time.Duration) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	label := "Downloading and compiling"
	if b.download != "" {
		path := b.download
		if len(path) > 44 {
			path = path[:41] + "..."
		}
		label = "Downloading " + path
	} else if b.packages == 1 {
		label = "Compiling (1 package)"
	} else if b.packages > 1 {
		label = fmt.Sprintf("Compiling (%d packages)", b.packages)
	}
	return fmt.Sprintf("[2/5] %s  %s", label, elapsed.Truncate(time.Second))
}

// Only the owner of the terminal writes progress. Join the Go command on
// every path, including cancellation, before cleaning up its build directory.
func (p updateProgress) build(run func(*buildProgress) error) error {
	var status buildProgress
	if !p.tty {
		p.step(2, "Downloading and compiling")
		return run(&status)
	}
	start := time.Now()
	fmt.Fprint(p.out, status.line(0))
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	done := make(chan error, 1)
	go func() { done <- run(&status) }()
	for {
		select {
		case err := <-done:
			fmt.Fprintf(p.out, "\r\x1b[2K%s\n", status.line(time.Since(start)))
			return err
		case <-ticker.C:
			fmt.Fprintf(p.out, "\r\x1b[2K%s", status.line(time.Since(start)))
		}
	}
}
