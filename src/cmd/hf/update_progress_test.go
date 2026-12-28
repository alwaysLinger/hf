package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestUpdateBuildProgress(t *testing.T) {
	var status buildProgress
	write := func(chunk string) {
		t.Helper()
		if n, err := status.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatalf("%v %d", err, n)
		}
	}
	write("go: down")
	write("loading github.com/hyperf/hf v1.2.3\n")
	if line := status.line(2 * time.Second); !strings.Contains(line, "github.com/hyperf/hf") || !strings.Contains(line, "2s") {
		t.Fatal(line)
	}
	write("go: downloading https://user:token@example.com v1.2.3\n")
	write("go: downloading private.example/secret\x1b[0m v1.0.0\n")
	write("go: error: https://token@example.com\n")
	if line := status.line(time.Second); strings.Contains(line, "secret") || strings.Contains(line, "token") || strings.Contains(line, "\x1b") {
		t.Fatal(line)
	}
	write(strings.Repeat("x", 64<<10) + "\nnet/http\r\ngithub.com/hy")
	write("perf/hf/src/cmd/hf\n# linker diagnostics\n")
	if line := status.line(4 * time.Second); !strings.Contains(line, "2 packages") || !strings.Contains(line, "4s") {
		t.Fatal(line)
	}
}

func TestUpdateProgressOutput(t *testing.T) {
	for _, tty := range []bool{false, true} {
		var buf bytes.Buffer
		p := updateProgress{out: &buf, tty: tty}
		p.step(1, "Resolving")
		err := p.build(func(status *buildProgress) error {
			fmt.Fprintln(status, "fmt")
			return fmt.Errorf("test failure")
		})
		if err == nil || err.Error() != "test failure" {
			t.Fatal("lost build error", err)
		}
		out := buf.String()
		if !strings.Contains(out, "[1/5]") || !strings.Contains(out, "[2/5]") || strings.Contains(out, "\r") != tty || !strings.HasSuffix(out, "\n") {
			t.Fatalf("tty %v output %q", tty, out)
		}
	}
}
