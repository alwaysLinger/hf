package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hyperf/hf"
)

func TestInvalidScaffold(t *testing.T) {
	for _, v := range []string{"latest", "main", "v1", "v2.0.0", "v1.0.0+build", "v1.2.3\nreplace foo => bar"} {
		if err := hf.CreateVersion(filepath.Join(t.TempDir(), "app"), "example.org/p", v); err == nil {
			t.Fatal(v)
		}
	}
	for _, name := range []string{"", hf.Framework, "../../x", "bad\nkey", "/x", hf.Framework + "/config"} {
		if err := hf.Create(filepath.Join(t.TempDir(), "app"), name); err == nil {
			t.Fatal(name)
		}
	}
	for _, name := range []string{"main", "func", "testdata", "../staff", "a-b", "serve", "vendor", "internal"} {
		for _, kind := range []string{"module", "api", "rpc", "job", "consumer", "command"} {
			if err := run([]string{"make", kind, name, t.TempDir()}); err == nil || !strings.Contains(err.Error(), "invalid module name") {
				t.Fatal(kind, name, err)
			}
		}
	}
	for _, name := range []string{"reports:show", "reports ../show", "reports --help", "serve show", "reports  show", "reports show\n"} {
		if err := run([]string{"make", "command", name, t.TempDir()}); err == nil || !strings.Contains(err.Error(), "invalid module name") {
			t.Fatalf("accepted invalid command %q: %v", name, err)
		}
	}
}

func TestPinnedStarterImports(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "modules", "app")
	if err := os.MkdirAll(app, 0700); err != nil {
		t.Fatal(err)
	}
	// A local schedule imports a runtime package, not a component.
	src := []byte("package app\nimport _ \"" + hf.Framework + "/schedule\"\n")
	if err := os.WriteFile(filepath.Join(app, "entry.go"), src, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, file string
	}{
		{"missing", ""}, {"empty", ""}, {"test_only", "job_test.go"}, {"provided", "job.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			pkg := filepath.Join(dir, "schedule")
			if tc.name != "missing" {
				if err := os.Mkdir(pkg, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.file != "" {
				if err := os.WriteFile(filepath.Join(pkg, tc.file), []byte("package schedule\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			data, err := json.Marshal(map[string]string{"Dir": dir, "Version": "v0.0.1"})
			if err != nil {
				t.Fatal(err)
			}
			err = checkStarterComponents(root, data)
			if tc.name == "provided" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			d, ok := errors.AsType[*commandDiagnostic](err)
			if !ok || d.Code != "framework_incompatible" || !strings.Contains(err.Error(), "v0.0.1 does not provide "+hf.Framework+"/schedule") {
				t.Fatal("missing pinned package diagnostic:", err)
			}
		})
	}
}

func TestNewRabbitPublisher(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	// Cache the adapter with the framework's own checksums before going offline.
	if _, err := goOutput(".", "list", "-mod=readonly", "-deps", "../../queue/rabbit"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOPROXY", "off")
	t.Setenv("GONOPROXY", "none")
	root := filepath.Join(t.TempDir(), "demo")
	if err := run([]string{"new", "--preset", "minimal", "--with", "rabbit", root}); err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(root, "pubcheck")
	if err := os.Mkdir(probe, 0700); err != nil {
		t.Fatal(err)
	}
	const src = `package pubcheck
import "github.com/hyperf/hf/queue/rabbit"
var _ = rabbit.NewPublisher
`
	if err := os.WriteFile(filepath.Join(probe, "verify.go"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := goOutput(root, "build", "-mod=readonly", "./pubcheck"); err != nil {
		t.Fatal(err)
	}
	// The application and embedded runtime must both work independently.
	sums, err := os.ReadFile("../../go.sum")
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	for line := range bytes.Lines(sums) {
		if bytes.HasPrefix(line, []byte("github.com/rabbitmq/amqp091-go ")) {
			want.Write(line)
		}
	}
	for _, dir := range []string{root, filepath.Join(root, "framework")} {
		if _, err := goOutput(dir, "build", "-mod=readonly", hf.Framework+"/queue/rabbit"); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dir, "go.sum"))
		if err != nil || want.Len() == 0 || !bytes.Contains(data, want.Bytes()) || bytes.Contains(data, []byte("github.com/redis/")) {
			t.Fatalf("wrong dependency checksums in %s: %s (%v)", dir, data, err)
		}
	}
	if p := planQuery(t, root, "", "upgrade", "--plan"); len(p.Changes) != 0 {
		t.Fatalf("fresh rabbit project differs from the bundled runtime: %+v", p.Changes)
	}
}

func TestProjectWorkflow(t *testing.T) {
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	parent := t.TempDir()
	file := filepath.Join(parent, "go.work")
	work := []byte("go 1.26.0\nuse .\n")
	if err := os.WriteFile(file, work, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOWORK", file)
	target := filepath.Join(parent, "sample")
	if err := run([]string{"new", target, "example.org/sample"}); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("GOWORK") != file {
		t.Fatal("environment not restored")
	}
	if b, err := os.ReadFile(file); err != nil || !bytes.Equal(b, work) {
		t.Fatal("modified parent workspace")
	}
	t.Setenv("GOWORK", "off")
	if err := run([]string{"new", target}); err == nil {
		t.Fatal("overwrote project")
	}
	failed := filepath.Join(parent, "failed")
	t.Setenv("GOMODCACHE", filepath.Join(parent, "empty"))
	if err := run([]string{"new", "--require", "v0.0.1", failed}); err == nil {
		t.Fatal("offline version accepted")
	}
	if _, err := os.Stat(failed); !os.IsNotExist(err) {
		t.Fatal("left failed project")
	}
	if err := run([]string{"make", "module", "catalog", target}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"make", "module", "catalog", target}); err == nil {
		t.Fatal("overwrote module")
	}
	manifest := filepath.Join(target, "wired", "manifest.json")
	before, err := os.ReadFile(manifest)
	if err != nil || !bytes.Contains(before, []byte("/catalog")) {
		t.Fatal(err)
	}
	if err := run([]string{"make", "module", "notify", target}); err == nil || !strings.Contains(err.Error(), "duplicate command") {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "modules", "notify")); !os.IsNotExist(err) {
		t.Fatal("left invalid module")
	}
	if b, err := os.ReadFile(manifest); err != nil || !bytes.Equal(before, b) {
		t.Fatal("modified manifest")
	}
	if err := run([]string{"check", target}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HF_HTTP_ADDR", "127.0.0.1:0")
	t.Setenv("HF_HTTP_MAX_JSON_BYTES", "100")
	t.Setenv("HF_SHUTDOWN_GRACE", "3s")
	if err := run([]string{"doctor", target}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HF_HTTP_MAX_JSON_BYTES", "invalid-secret")
	if err := run([]string{"doctor", target}); err == nil || strings.Contains(err.Error(), "invalid-secret") {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, append(before, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"check", target}); err == nil {
		t.Fatal("missed stale output")
	}
}
