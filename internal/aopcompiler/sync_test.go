package aopcompiler

import (
	"bytes"
	"go/format"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshots(t *testing.T) {
	t.Setenv("GOWORK", "off")
	dir := t.TempDir()
	path := filepath.Join(dir, "src.go")
	src := []byte(sample + `func RunTwo(){}
var _=a.Weave(RunTwo,a.WithAspect(a.Func(Trace)))
const marker = "//hyperf:aop:generated:begin"
`)
	testModule(t, dir)
	if err := os.WriteFile(path, src, 0640); err != nil {
		t.Fatal(err)
	}
	original, _ := os.Stat(path)
	sync := func(mode string) {
		t.Helper()
		if err := Sync(dir, ".", mode, nil); err != nil {
			t.Fatal(err)
		}
	}
	if Sync(dir, ".", "check", nil) == nil {
		t.Fatal("missed stale file")
	}
	sync("sync")
	first, _ := os.Stat(path)
	sync("check")
	sync("sync")
	next, _ := os.Stat(path)
	data, _ := os.ReadFile(path)
	if !os.SameFile(first, next) || !bytes.Contains(data, []byte("// func RunTwo(")) || next.Mode().Perm() != original.Mode().Perm() {
		t.Fatal(string(data))
	}
	// Running gofmt on a synced file must keep sync --check passing (no trailing space on empty comment lines).
	formatted, err := format.Source(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, formatted, 0640); err != nil {
		t.Fatal(err)
	}
	sync("check")
	sync("sync")
	sync("check")

	// Converting a synced file to CRLF must keep check, sync and clean working and restore exact CRLF bytes.
	formattedSrc, err := format.Source(src)
	if err != nil {
		t.Fatal(err)
	}
	crlfOrig := bytes.ReplaceAll(src, []byte("\n"), []byte("\r\n"))
	crlfFormatted := bytes.ReplaceAll(formattedSrc, []byte("\n"), []byte("\r\n"))
	crlfSynced := bytes.ReplaceAll(formatted, []byte("\n"), []byte("\r\n"))
	if err := os.WriteFile(path, crlfSynced, 0640); err != nil {
		t.Fatal(err)
	}
	sync("check")
	sync("sync")
	sync("clean")
	data, _ = os.ReadFile(path)
	if !bytes.Equal(data, crlfFormatted) {
		t.Fatalf("clean after CRLF did not match original CRLF bytes:\ngot:  %q\nwant: %q", data, crlfFormatted)
	}

	// Original without trailing newline (LF and CRLF) plus hand-written trailing comment.
	for name, body := range map[string][]byte{
		"no-eof-lf":   bytes.TrimSuffix(src, []byte("\n")),
		"no-eof-crlf": bytes.TrimSuffix(crlfOrig, []byte("\r\n")),
		"handwritten": append(bytes.Clone(src), []byte("// hand-written note\n")...),
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(path, body, 0640); err != nil {
				t.Fatal(err)
			}
			sync("sync")
			sync("check")
			sync("clean")
			got, _ := os.ReadFile(path)
			if !bytes.Equal(got, body) {
				t.Fatalf("%s: clean mismatch\ngot:  %q\nwant: %q", name, got, body)
			}
		})
	}

	// Misplaced snapshot block must still be rejected.
	bad := append(bytes.Clone(src), []byte("//hyperf:aop:generated:begin\n// stale\n//hyperf:aop:generated:end\n")...)
	if err := os.WriteFile(path, bad, 0640); err != nil {
		t.Fatal(err)
	}
	if err := Sync(dir, ".", "check", nil); err == nil || !strings.Contains(err.Error(), "unexpected AOP snapshot location") {
		t.Fatalf("expected unexpected snapshot location error, got %v", err)
	}
}
