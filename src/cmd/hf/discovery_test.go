package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestToolHelp(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GOWORK", filepath.Join(dir, "missing"))
	t.Setenv("PATH", dir)
	for _, tool := range toolCommands {
		var text bytes.Buffer
		if err := writeHelp(&text, strings.Fields(tool.Name)); err != nil {
			t.Fatal(err)
		}
		got := text.String()
		if !strings.Contains(got, tool.Usage+"\n") || tool.Name != "build" && strings.Contains(got, "hf build [") {
			t.Errorf("help %s: %q", tool.Name, got)
		}
	}
	for _, cmd := range []string{"aop explain", "aop gen", "aop preview", "aop usages", "go", "build", "make api", "skills", "skills install", "skills uninstall", "skills update"} {
		got := discoveryQuery(t, dir, true, append([]string{"help"}, strings.Fields(cmd)...)...)
		if !strings.Contains(got, "hf "+cmd+" ") || strings.Contains(got, "hf new ") {
			t.Fatal(got)
		}
	}
	if got := discoveryQuery(t, dir, true, "list"); got != usage+"\n" || len(toolCommands) != 52 {
		t.Fatal("tool inventory changed")
	}
	for _, args := range [][]string{
		{"help", "missing"}, {"help", "make", "api", "other"}, {"help", "make api"},
		{"help", "--app"}, {"help", "--app", ""}, {"help", "--app", "ping", "a", "b"},
		{"list", "--app", "--json", "--json"}, {"list", "--app", "--app"},
		{"list", "--app", "a", "b"}, {"list", "--app", "--bad"}, {"list", "--app", ""},
	} {
		discoveryQuery(t, dir, false, args...)
	}
}

func TestDiscoveryRoot(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	module := func(rel, text string) string {
		t.Helper()
		root := filepath.Join(parent, rel)
		if err := os.MkdirAll(filepath.Join(root, "modules", "orders"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return root
	}
	const app = "module example.org/app\nrequire github.com/hyperf/hf v0.0.0\n"
	outer := module("demo", app)
	nested := module("demo/modules/orders/nested", app)
	other := module("demo/other", "module example.org/other\n")
	repo := module("repo", "module github.com/hyperf/hf\n")
	src := filepath.Join(repo, "src")
	if err := os.Mkdir(src, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(repo, "modules"), filepath.Join(src, "modules")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(outer, "modules", "orders"))
	for dir, want := range map[string]string{
		".": outer, nested: nested, "nested/modules": nested, outer: outer,
		repo: src, src: src, filepath.Join(src, "modules", "orders"): src,
	} {
		if got, err := discoveryRoot(dir); err != nil || got != want {
			t.Errorf("root(%s) = %q, %v, want %q", dir, got, err, want)
		}
	}
	module("repo/src", "module example.org/unrelated\n")
	for _, dir := range []string{repo, src, parent, other, filepath.Join(other, "modules", "orders"), filepath.Join(outer, "missing"), filepath.Join(outer, "go.mod")} {
		if got, err := discoveryRoot(dir); err == nil {
			t.Errorf("selected %s from %s", got, dir)
		}
	}
}

func TestDiscoveryFlags(t *testing.T) {
	for input, want := range map[string]string{
		"":                                 "-buildvcs=false",
		"-mod=mod -race -tags=ready,local": "-buildvcs=false -mod=readonly -race -tags=ready,local",
		"-mod=vendor -buildvcs=true":       "-buildvcs=false -mod=vendor",
	} {
		if got, err := discoveryFlags(input); err != nil || got != want {
			t.Errorf("discoveryFlags(%q) = %q, %v, want %q", input, got, err, want)
		}
	}
	for _, flag := range []string{"-o=artifact", "-toolexec=program", "--overlay=config.json", "-debug-actiongraph=graph.json", "-gcflags=-cpuprofile=profile", "'-tags=demo'-o=file"} {
		if _, err := discoveryFlags(flag); err == nil {
			t.Errorf("accepted %q", flag)
		}
	}
}
