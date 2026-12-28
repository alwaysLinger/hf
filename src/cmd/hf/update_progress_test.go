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
	if line := status.line(2*time.Second, false); !strings.Contains(line, "github.com/hyperf/hf") || !strings.Contains(line, "2s") {
		t.Fatal(line)
	}
	write("go: downloading https://user:token@example.com v1.2.3\n")
	write("go: downloading private.example/secret\x1b[0m v1.0.0\n")
	write("go: error: https://token@example.com\n")
	if line := status.line(time.Second, false); strings.Contains(line, "secret") || strings.Contains(line, "token") || strings.Contains(line, "\x1b") {
		t.Fatal(line)
	}
	write(strings.Repeat("x", 64<<10) + "\nnet/http\r\ngithub.com/hy")
	write("perf/hf/src/cmd/hf\n# linker diagnostics\n")
	if line := status.line(4*time.Second, false); !strings.Contains(line, "2 packages") || !strings.Contains(line, "4s") {
		t.Fatal(line)
	}
}

func TestUpdateProgressOutput(t *testing.T) {
	for _, tty := range []bool{false, true} {
		var buf bytes.Buffer
		p := updateProgress{out: &buf, tty: tty}
		p.step(1, "Resolving")
		err := p.build("", "", func(status *buildProgress) error {
			fmt.Fprintln(status, "fmt")
			return fmt.Errorf("test failure")
		})
		if err == nil || err.Error() != "test failure" {
			t.Fatal("lost build error", err)
		}
		out := buf.String()
		if strings.Contains(out, "2/2") || !strings.Contains(out, "[1/5]") || !strings.Contains(out, "[2/5]") || strings.Contains(out, "\r") != tty || !strings.HasSuffix(out, "\n") {
			t.Fatalf("tty %v output %q", tty, out)
		}
	}
}

func TestUpdateProgressMilestones(t *testing.T) {
	var buf bytes.Buffer
	p := updateProgress{out: &buf, tty: true}
	err := p.build("", mainBuild, func(b *buildProgress) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if text := buf.String(); !strings.Contains(text, "0/2") || !strings.Contains(text, "2/2") || !strings.Contains(text, "0 packages") {
		t.Fatal(text)
	}
	buf.Reset()
	for n := 0; n <= 4; n++ {
		p.verification(n)
	}
	for _, token := range []string{"0/4", "1/4", "2/4", "3/4", "4/4", "module", "version", "platform", "hf version"} {
		if !strings.Contains(buf.String(), token) {
			t.Errorf("missing %q in %q", token, buf.String())
		}
	}
}

func TestUpdateInvalidVerificationProgress(t *testing.T) {
	var buf bytes.Buffer
	p := updateProgress{out: &buf, tty: true}
	if _, err := p.verifyHF(t.Context(), t.TempDir()+"/missing", mainBuild); err == nil {
		t.Fatal("accepted missing tool")
	}
	if out := buf.String(); !strings.Contains(out, "0/4") || strings.Contains(out, "1/4") || strings.Contains(out, "Verified") || !strings.HasSuffix(out, "\n") {
		t.Fatalf("misleading progress %q", out)
	}
}
