package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bundle "github.com/hyperf/hf/src"
	"github.com/hyperf/hf/src/internal/compiler"
)

func TestBuiltAppHelp(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	root := filepath.Join(t.TempDir(), "my project")
	if err := bundle.CreateProject(root, "example.org/hello", bundle.ProjectOptions{Preset: "minimal"}); err != nil {
		t.Fatal(err)
	}
	// A pre-existing command with no help metadata, a command called "help"
	// and a command whose public help text must survive Go source quoting.
	const source = `package app
import ("context"; "strings")

// Private note: never print this.
//hyperf:command ping
func Ping(_ context.Context, args []string) (string, error) { return strings.Join(args, "|"), nil }

//hyperf:command help
func Help(context.Context, []string) (string, error) { return "custom", nil }

//hyperf:command hello
//hf:summary Greet "everyone" 100% {{safe}}.
//hf:usage hello NAME
//hf:example hello "Go user"
func Hello(context.Context, []string) (string, error) { panic("unexpected command execution") }
`
	if err := os.WriteFile(filepath.Join(root, "modules", "app", "custom.go"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := compiler.Generate(root, false); err != nil {
		t.Fatal(err)
	}
	mainFile := filepath.Join(root, "main.go")
	before, err := os.ReadFile(mainFile)
	if err != nil {
		t.Fatal(err)
	}

	// The virtual build input must never shadow a user's file.
	collision := filepath.Join(root, appHelpFile)
	const occupied = "package main\n// belongs to user\n"
	if err := os.WriteFile(collision, []byte(occupied), 0600); err != nil {
		t.Fatal(err)
	}
	if err := buildProject([]string{root}); err == nil || !strings.Contains(err.Error(), appHelpFile) {
		t.Fatalf("source collision: %v", err)
	}
	if got, err := os.ReadFile(collision); err != nil || string(got) != occupied {
		t.Fatal("existing source changed")
	}
	if err := os.Remove(collision); err != nil {
		t.Fatal(err)
	}
	if err := buildProject([]string{root}); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(mainFile); err != nil || !bytes.Equal(before, after) {
		t.Fatal("changed main.go")
	}
	if _, err := os.Lstat(collision); !os.IsNotExist(err) {
		t.Fatalf("unexpected build input in project: %v", err)
	}

	bin := filepath.Join(root, "dist", "app")
	empty := t.TempDir()
	invoke := func(offline bool, args ...string) (string, string, int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = root
		cmd.Env = []string{"HF_ENV=local"}
		if offline {
			cmd.Dir = empty
			cmd.Env = []string{"HF_ENV=production", "HF_CONFIG_DIR=" + filepath.Join(empty, "missing"), "HF_HTTP_ADDR=invalid"}
		}
		var out, diagnostic bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diagnostic
		if err := cmd.Run(); err != nil && (ctx.Err() != nil || cmd.ProcessState == nil) {
			t.Fatalf("%q: %v", args, err)
		}
		return out.String(), diagnostic.String(), cmd.ProcessState.ExitCode()
	}
	for _, flag := range []string{"--help", "-h"} {
		for name, parts := range map[string][]string{
			"":         {"Usage:", "serve [address]", "app:info", "app:preflight", "hello", "help", "ping"},
			"serve":    {"app serve [address]", "HF_HTTP_ADDR", "http.addr", "127.0.0.1:19503"},
			"hello":    {`Greet "everyone" 100% {{safe}}.`, "app hello NAME", `app hello "Go user"`},
			"ping":     {"app ping [ARG...]", "app ping -- --help"},
			"app:info": {"Show the application name", "app app:info"},
		} {
			args := []string{flag}
			if name != "" {
				args = []string{name, flag}
			}
			out, diag, code := invoke(true, args...)
			if code != 0 || diag != "" || strings.Contains(out, "LISTEN") || strings.Contains(out, "Private note") {
				t.Fatalf("%v: %d %q %q", args, code, out, diag)
			}
			rest := out
			for _, part := range parts {
				var found bool
				_, rest, found = strings.Cut(rest, part)
				if !found {
					t.Fatalf("%v: missing or misordered %q in %q", args, part, out)
				}
			}
		}
		if out, diag, code := invoke(true, "missing", flag); out != "" || code <= 0 || !strings.Contains(diag, `unknown command "missing"`) {
			t.Fatalf("unknown: %d %q %q", code, out, diag)
		}
		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"ping", "--", flag}, flag},
			{[]string{"ping", "text", flag}, "text|" + flag},
			{[]string{"ping", flag, "text"}, flag + "|text"},
			{[]string{"ping", "--", flag, "text"}, "--|" + flag + "|text"},
			{[]string{"ping", "--", "value"}, "--|value"},
			{[]string{"help"}, "custom"},
		} {
			if out, diag, code := invoke(false, tc.args...); code != 0 || diag != "" || out != tc.want+"\n" {
				t.Fatalf("%v: %d %q %q", tc.args, code, out, diag)
			}
		}
	}
	for _, args := range [][]string{nil, {"serve"}, {"ping", "ordinary"}} {
		if out, diag, code := invoke(true, args...); code <= 0 || diag == "" || strings.Contains(out, "Usage:") {
			t.Fatalf("expected normal startup for %q: %d %q %q", args, code, out, diag)
		}
	}
}
