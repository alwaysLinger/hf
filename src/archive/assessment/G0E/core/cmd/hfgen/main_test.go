package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

const fixture = `package core
//hf:provide
func Wire(e *Env) *App {return nil}
`

func TestCheckAndRegenerate(t *testing.T) {
	t.Chdir(t.TempDir())
	put := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func() []byte {
		t.Helper()
		b, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	put("input.go", fixture)
	put("fake_test.go", fixture)
	put("disabled.go", "//go:build ignore\n\n"+fixture)
	if run(true) == nil {
		t.Fatal("check should report a missing output")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("check wrote a file")
	}
	if err := run(false); err != nil {
		t.Fatal(err)
	}
	first := read()
	if !strings.Contains(string(first), "Wire(e)") || run(true) != nil {
		t.Fatal(string(first))
	}
	put("input.go", strings.Replace(fixture, "Wire", "Bind", 1))
	if run(true) == nil || !bytes.Equal(first, read()) {
		t.Fatal("stale output guard")
	}
	if run(false) != nil || run(true) != nil || !strings.Contains(string(read()), "Bind(e)") {
		t.Fatal("regeneration")
	}
	put(target, "package core\n")
	if run(false) == nil || string(read()) != "package core\n" {
		t.Fatal("overwrote a manual file")
	}
}
func TestReject(t *testing.T) {
	for _, pair := range []struct{ decl, problem string }{
		{"//hf:nope\nfunc F() int {return 0}", "invalid declaration"},
		{"//hf:wrap 0\n//hf:wrap 1\nfunc F() Middleware {return nil}", "unsupported"},
		{"//hf:listener -1\nfunc F() Listener {return nil}", "priority"},
		{"//hf:provide\nfunc F() int {return 1}", "unreachable"},
		{"//hf:provide\nfunc F(x *Env) *App {return nil}", "duplicate"},
		{"//hf:provide\nfunc F() (int, bool) {return 0, false}", "unsupported"},
	} {
		t.Run(pair.problem, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.WriteFile("fixture.go", []byte(fixture+"\n"+pair.decl+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			err := run(false)
			if err == nil || !strings.Contains(err.Error(), pair.problem) {
				t.Fatal(pair.problem, err)
			}
		})
	}
}
