package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const privateDiagnostic = "secret-must-not-be-disclosed"

// Exercise main without a terminal and verify the real exit status. Even
// on failure stdout must be one object, with no log lines or raw Go output.
func invokeJSON(t *testing.T, dir, failure string, args ...string) map[string]any {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), bin, append([]string{"-test.run=^TestDiscoveryCLIHelper$", "--"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "HF_DISCOVERY_HELPER=1", "GORACE=atexit_sleep_ms=0", schemaDSN+"="+privateDiagnostic)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	if strings.Contains(stdout.String()+stderr.String(), privateDiagnostic) {
		t.Fatalf("%s exposed a private value", args[0])
	}
	var result struct {
		Command string
		OK      bool
		Data    map[string]any
		Error   *struct{ Code, Message, Hint string }
	}
	if e := json.Unmarshal(stdout.Bytes(), &result); e != nil || result.Command != args[0] {
		t.Fatalf("%s: invalid JSON response %q, stderr %q, exit error %v", args[0], stdout.String(), stderr.String(), err)
	}
	if failure == "" {
		if err != nil || !result.OK || result.Data == nil || result.Error != nil {
			t.Fatalf("unexpected failure: %s (%v)", stdout.String(), err)
		}
	} else if err == nil || cmd.ProcessState.ExitCode() != 1 || result.OK || result.Data != nil ||
		result.Error == nil || result.Error.Code != failure || result.Error.Hint == "" || result.Error.Message == "" {
		t.Fatalf("expected %s and exit 1, got %s (%v)", failure, stdout.String(), err)
	}
	return result.Data
}

func TestJSONSystem(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOPROXY", "https://"+privateDiagnostic+"@invalid.test")
	data := invokeJSON(t, dir, "", "doctor", "--system", "--json")
	actual, err := goOutput(dir, "env", "GOVERSION")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"go_path", "go_root", "hf_path", "hf_version", "hf_source"} {
		if value, ok := data[key].(string); !ok || value == "" {
			t.Fatalf("missing %s in %v", key, data)
		}
	}
	if data["workspace"] != "off" || data["go_version"] != strings.TrimSpace(string(actual)) ||
		data["hf_go_version"] != runtime.Version() || data["hf_module"] != "github.com/hyperf/hf" {
		t.Fatalf("system report: %v", data)
	}
	if out := discoveryQuery(t, dir, true, "doctor", "--system"); !strings.Contains(out, "workspace: off") {
		t.Fatalf("system output: %q", out)
	}
	work := filepath.Join(dir, "go.work")
	if err := os.WriteFile(work, []byte("go 1.26.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOWORK", work)
	if data := invokeJSON(t, dir, "", "doctor", "--json", "--system"); data["workspace"] != work {
		t.Fatalf("workspace: %v", data)
	}
	if err := os.WriteFile(work, []byte("go 1.99.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	invokeJSON(t, dir, "go_incompatible", "doctor", "--system", "--json")
	if err := os.WriteFile(work, []byte(privateDiagnostic), 0600); err != nil {
		t.Fatal(err)
	}
	invokeJSON(t, dir, "invalid_workspace", "doctor", "--system", "--json")
	invokeJSON(t, dir, "invalid_arguments", "doctor", "--system", "--json", dir)
	t.Setenv("PATH", dir)
	invokeJSON(t, dir, "go_unavailable", "doctor", "--system", "--json")
}

func TestJSONProjectWorkflow(t *testing.T) {
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("HF_HTTP_ADDR", "127.0.0.1:0")
	t.Setenv("HF_HTTP_MAX_JSON_BYTES", "100")
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const dir = "service with spaces"
	root := filepath.Join(parent, dir)
	created := invokeJSON(t, parent, "", "new", "--preset", "minimal", "--json", dir)
	checked := invokeJSON(t, parent, "", "check", "--json", dir)
	diagnosed := invokeJSON(t, parent, "", "doctor", "--json", dir)
	for _, key := range []string{"dir", "declarations", "constructors"} {
		if created[key] == nil || created[key] != checked[key] || checked[key] != diagnosed[key] {
			t.Fatalf("%s: new %v, check %v, doctor %v", key, created, checked, diagnosed)
		}
	}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HF_HTTP_MAX_JSON_BYTES", privateDiagnostic)
	invokeJSON(t, root, "invalid_configuration", "doctor", "--json")
	t.Setenv("HF_HTTP_MAX_JSON_BYTES", "100")
	// An older bundled runtime lacks config/provider. Report the mismatch
	// without replacing the assembly or user files, then restore and retry.
	wire := read("wired/zz_hyperf.gen.go")
	if !strings.Contains(wire, `"github.com/hyperf/hf/config/provider"`) || strings.Contains(wire, `"github.com/hyperf/hf/provider"`) {
		t.Fatal("wrong generated provider import")
	}
	current := filepath.Join(root, "framework", "config", "provider")
	previous := filepath.Join(root, "framework", "provider")
	if err := os.Rename(current, previous); err != nil {
		t.Fatal(err)
	}
	incompatible := discoverySnapshot(t, root)
	invokeJSON(t, root, "framework_incompatible", "check", "--json")
	if !maps.Equal(incompatible, discoverySnapshot(t, root)) {
		t.Fatal("changed files in an incompatible application")
	}
	if err := os.Rename(previous, current); err != nil {
		t.Fatal(err)
	}
	invokeJSON(t, root, "", "check", "--json")
	manifest := read("wired/manifest.json")
	write("wired/manifest.json", manifest+"\n")
	for _, command := range []string{"check", "doctor", "build"} {
		invokeJSON(t, root, "stale_assembly", command, "--json")
	}
	if read("wired/manifest.json") != manifest+"\n" {
		t.Fatal("rewrote stale assembly")
	}
	write("wired/manifest.json", manifest)
	mod := read("go.mod")
	write("go.mod", strings.Replace(mod, "go 1.26.0", "go 1.99.0", 1))
	invokeJSON(t, root, "go_incompatible", "check", "--json")
	write("go.mod", mod)
	write("probe.go", "package main\nimport _ \"invalid.test/"+privateDiagnostic+"\"\n")
	invokeJSON(t, root, "dependency_unavailable", "build", "--json")
	write("probe.go", "package main\nvar _ = missingSymbol\n")
	invokeJSON(t, root, "build_failed", "build", "--json")
	if err := os.Remove(filepath.Join(root, "probe.go")); err != nil {
		t.Fatal(err)
	}
	built := invokeJSON(t, parent, "", "build", "--json", dir)
	if built["dir"] != filepath.Join(root, "dist") || built["sha256"] != strings.Fields(read("dist/SHA256SUMS"))[0] {
		t.Fatalf("build result %v", built)
	}
	before := discoverySnapshot(t, root)
	invokeJSON(t, parent, "destination_exists", "new", "--json", dir)
	invokeJSON(t, parent, "destination_exists", "build", "--json", dir)
	if !maps.Equal(before, discoverySnapshot(t, root)) {
		t.Fatal("existing destination changed")
	}
	t.Setenv("GOMODCACHE", filepath.Join(parent, "empty"))
	invokeJSON(t, parent, "dependency_unavailable", "new", "--json", "--require", "v0.0.1", "failed")
	for _, name := range []string{"failed", ".hf-new-*", dir + "/.hf-build-*"} {
		if files, err := filepath.Glob(filepath.Join(parent, name)); err != nil || len(files) > 0 {
			t.Fatalf("left partial output %v, %v", files, err)
		}
	}
}

func TestJSONArguments(t *testing.T) {
	dir := t.TempDir()
	for _, command := range []string{"new", "build", "check", "doctor"} {
		invokeJSON(t, dir, "invalid_arguments", command, "--json", "--json")
		invokeJSON(t, dir, "invalid_arguments", command, "--json", "--"+privateDiagnostic)
	}
	invokeJSON(t, dir, "invalid_arguments", "new", "--preset", "--json", "minimal", "not-created")
	if _, err := os.Stat(filepath.Join(dir, "not-created")); !os.IsNotExist(err) {
		t.Fatal("created output from malformed options")
	}
}

func TestJSONUnknownFailure(t *testing.T) {
	var out bytes.Buffer
	err := writeJSONResult(&out, "example", privateDiagnostic, errors.New(privateDiagnostic))
	if err == nil || strings.Contains(err.Error()+out.String(), privateDiagnostic) || !strings.Contains(out.String(), `"code":"command_failed"`) {
		t.Fatal("unsafe fallback for unknown failure")
	}
}

func TestJSONWeaveDiagnostics(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "")
	root := filepath.Join(t.TempDir(), "demo")
	if err := run([]string{"new", "--preset", "minimal", root, "example.org/demo"}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"make", "component", "notice", root}); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(root, "modules", "component_notice")
	const file = "zz_hyperf_weave.gen.go"
	path := filepath.Join(pkg, file)
	wrapper, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	invokeJSON(t, root, "stale_assembly", "check", "--json")
	if text := discoveryQuery(t, root, false, "check"); !strings.Contains(text, file+" is missing or stale, regenerate wrappers") {
		t.Fatal(text)
	}
	stale := append(bytes.Clone(wrapper), '\n')
	if err := os.WriteFile(path, stale, 0644); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"doctor", "build"} {
		invokeJSON(t, root, "stale_assembly", cmd, "--json")
	}

	// Register the same package outside modules/. The host's hf generate
	// cannot refresh wrappers that belong to an imported component.
	if err := os.WriteFile(path, wrapper, 0644); err != nil {
		t.Fatal(err)
	}
	component := filepath.Join(root, "notice")
	if err := os.Rename(pkg, component); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"component", "add", "example.org/demo/notice", root}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(component, file), stale, 0644); err != nil {
		t.Fatal(err)
	}
	invokeJSON(t, root, "assembly_failed", "check", "--json")
	if text := discoveryQuery(t, root, false, "check"); !strings.Contains(text, "missing or stale component wrappers: regenerate in the component repository") {
		t.Fatal(text)
	}
}
