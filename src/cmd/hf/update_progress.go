package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	bundle "github.com/hyperf/hf/src"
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
	mu             sync.Mutex
	partial        []byte
	dropping       bool
	download       string
	packages       int
	cache, version string
	cachedAtStart  bool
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

func updateMeter(done, total int) string {
	return fmt.Sprintf("[%s%s] %d/%d", strings.Repeat("#", done), strings.Repeat("-", total-done), done, total)
}

// The two milestones are availability of HF's archive and a successful
// install into the staging directory. Neither represents a time estimate.
func (b *buildProgress) line(elapsed time.Duration, complete bool) string {
	size, ready := hfArchiveBytes(b.cache, b.version)
	b.mu.Lock()
	packages, download := b.packages, b.download
	b.mu.Unlock()
	done := 0
	if ready || packages > 0 {
		done = 1
	}
	if complete {
		done = 2
	}
	archive := ""
	if size > 0 {
		archive = fmt.Sprintf("HF %.1f MiB ", float64(size)/(1<<20))
		if b.cachedAtStart {
			archive += "cached "
		}
	}
	label := "Waiting for Go"
	switch {
	case complete:
		label = "Built"
	case download != "" && (download != bundle.Framework || !ready):
		if len(download) > 30 {
			download = download[:27] + "..."
		}
		label = "Downloading " + download
	case done == 1:
		label = "Compiling"
	}
	if done > 0 && (complete || download == "" || download == bundle.Framework) {
		if packages == 1 {
			label += " (1 package)"
		} else {
			label += fmt.Sprintf(" (%d packages)", packages)
		}
	}
	if !complete {
		// A direct VCS fetch may not expose any bytes until Git returns.
		label += " " + string(`|/-\`[int(elapsed/(250*time.Millisecond))%4])
	}
	return fmt.Sprintf("[2/5] %s %s%s  %s", updateMeter(done, 2), archive, label, elapsed.Truncate(time.Second))
}

func (p updateProgress) verification(done int) {
	if !p.tty {
		if done == 0 {
			p.step(3, "Verifying module, version, platform and hf version")
		}
		return
	}
	next := [...]string{"Checking module", "Checking version", "Checking platform", "Running hf version", "Verified"}
	fmt.Fprintf(p.out, "\r\x1b[2K[3/5] %s %s", updateMeter(done, 4), next[done])
}

// Only the owner of the terminal writes progress. Join the Go command on
// every path, including cancellation, before cleaning up its build directory.
func (p updateProgress) build(cache, version string, run func(*buildProgress) error) error {
	var status buildProgress
	if !p.tty {
		p.step(2, "Downloading and compiling")
		return run(&status)
	}
	status.cache, status.version = cache, version
	_, status.cachedAtStart = hfArchiveBytes(cache, version)
	start := time.Now()
	fmt.Fprint(p.out, status.line(0, false))
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	done := make(chan error, 1)
	go func() { done <- run(&status) }()
	for {
		select {
		case err := <-done:
			fmt.Fprintf(p.out, "\r\x1b[2K%s\n", status.line(time.Since(start), err == nil))
			return err
		case <-ticker.C:
			fmt.Fprintf(p.out, "\r\x1b[2K%s", status.line(time.Since(start), false))
		}
	}
}
