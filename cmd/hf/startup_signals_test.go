//go:build unix

package main

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hyperf/hf"
)

func TestGeneratedStartupSignals(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOPROXY", "off")
	root := filepath.Join(t.TempDir(), "demo")
	if err := hf.CreateProject(root, "example.org/demo", hf.ProjectOptions{Preset: "minimal"}); err != nil {
		t.Fatal(err)
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	main := filepath.Join(root, "main.go")
	entry := read(main)
	dir := filepath.Join(root, "modules", "probe")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "hooks.go", read("testdata/startup/hooks.go"))
	build := func(wantMain string) {
		t.Helper()
		if err := run([]string{"generate", root}); err != nil {
			t.Fatal(err)
		}
		if read(main) != wantMain {
			t.Fatal("generation changed main.go")
		}
		runCmd(t, root, "go", "build", "-buildvcs=false", "-o", "app", ".")
	}

	// A runtime upgrade alone cannot move signal handling before wired.Build.
	const legacy = `package main
import ("os"; "example.org/demo/wired"; "github.com/hyperf/hf/kernel")
func main() {
    app, err := wired.Build()
    if err == nil { err = kernel.Run(app, os.Args[1:]) }
    if err != nil { os.Exit(1) }
}
`
	const acquired = "open1 open2 start1 start2"
	const rollback = " stop2 stop1 close2 close1"
	const ready = acquired + " start3 LISTEN stop3"
	writeTestFile(t, root, "main.go", legacy)
	build(legacy)
	t.Run("legacy", func(t *testing.T) {
		checkSignalExit(t, root, "start", "start2", "", -1, acquired, "")
	})

	writeTestFile(t, root, "main.go", entry)
	build(entry)
	for _, tc := range []struct {
		mode, first, second string
		code                int
		trace, diagnostic   string
	}{
		{"fail", "", "", 1, acquired + rollback, "failed"},
		{"start", "start2", "", 1, acquired + " canceled" + rollback, "context canceled"},
		{"timeout", "start2", "", 1, acquired + " canceled stop2 expired stop1 close2 close1", "context deadline exceeded"},
		{"ready", "LISTEN", "", 0, ready + rollback, ""},
		{"twice", "start2", "canceled", 143, acquired + " canceled", ""},
		{"running", "LISTEN", "stop3", 143, ready, ""},
		{"stuck", "start2", "", 124, acquired + " canceled", ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			checkSignalExit(t, root, tc.mode, tc.first, tc.second, tc.code, tc.trace, tc.diagnostic)
		})
	}

	// Context-aware configuration runs before the kernel acquires resources.
	writeTestFile(t, dir, "config.go", read("testdata/startup/config.go"))
	build(entry)
	t.Run("config", func(t *testing.T) {
		checkSignalExit(t, root, "config", "config", "", 1, "config canceled", "config provider failed")
	})
}

func checkSignalExit(t *testing.T, root, mode, first, second string, code int, trace, diagnostic string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(root, "app"), "serve", "127.0.0.1:0")
	cmd.Dir = root
	cmd.Env = []string{"HF_ENV=local", "HF_SHUTDOWN_GRACE=100ms", "SIGNAL_AT=" + mode, "GORACE=atexit_sleep_ms=0"}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}

	var events []string
	scanner := bufio.NewScanner(out)
	var sent time.Time
	for scanner.Scan() {
		event := scanner.Text()
		if strings.HasPrefix(event, "LISTEN 127.0.0.1:") {
			// LISTEN precedes Serve. Confirm the real socket admits traffic.
			client := http.Client{Timeout: 3 * time.Second}
			resp, err := client.Get("http://" + strings.TrimPrefix(event, "LISTEN ") + "/readyz")
			if err != nil {
				t.Error(err)
			} else {
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Errorf("readiness: %v", resp.Status)
				}
			}
			event = "LISTEN"
		}
		events = append(events, event)
		if event != "" && (event == first || event == second) {
			sent = time.Now()
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Error(err)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Error(err)
	}
	err = cmd.Wait()
	elapsed := time.Since(sent)
	got := strings.Join(events, " ")
	if ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || got != trace ||
		!strings.Contains(stderr.String(), diagnostic) || diagnostic == "" && stderr.Len() != 0 {
		t.Fatalf("wait=%v trace=%q stderr=%q, want code=%d trace=%q diagnostic=%q", err, got, stderr.String(), code, trace, diagnostic)
	}
	if code == -1 && cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGTERM {
		t.Fatalf("unexpected legacy exit: %v", err)
	}
	if code == 124 && (elapsed < 10*time.Second || elapsed > 12*time.Second) || second != "" && elapsed > 5*time.Second {
		t.Fatalf("unexpected wait after SIGTERM: %v", elapsed)
	}
	if !sent.IsZero() {
		t.Logf("exit %d after %v, %s", code, elapsed, got)
	} else {
		t.Logf("exit %d, %s", code, got)
	}
}
