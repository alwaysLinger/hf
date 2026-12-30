package main

import (
	"bufio"
	"context"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Follow the same scoped dependency from a component's declarations to a
// deployment. The handlers check pointer identity, including the explicit
// handle, and the process log observes creation and release across calls.
func TestEntryPlan(t *testing.T) {
	repo, hf := buildAOPCLI(t, "hf")
	t.Setenv("HF_ENV", "local")
	t.Setenv("HF_CONFIG_DIR", "")
	t.Setenv("HF_SECRETS_DIR", "")
	root := filepath.Join(t.TempDir(), "app")
	runCmd(t, repo, hf, "new", "--preset", "minimal", root, "example.org/app")
	const component = "example.org/probe"
	plugin := filepath.Join(root, "plugin")
	planMust(t, os.Mkdir(plugin, 0755))
	writeTestFile(t, plugin, "go.mod", "module "+component+"\n\ngo 1.26.0\nrequire github.com/hyperf/hf v0.0.0\n")
	body, err := os.ReadFile("testdata/entry/probe.go")
	planMust(t, err)
	runCmd(t, root, "go", "mod", "edit", "-require="+component+"@v0.0.0", "-replace="+component+"=./plugin")
	// A wire destination would compile, then fail when the registry starts.
	writeTestFile(t, plugin, "entry.go", strings.ReplaceAll(string(body), "proof.job", "hf.trace.v1.proof"))
	runCmdFail(t, root, hf, `"hf.trace.v1." is reserved for traced jobs, choose another job name`, "component", "add", component)
	writeTestFile(t, plugin, "entry.go", string(body))
	runCmd(t, root, hf, "component", "add", component)
	runCmd(t, root, hf, "check")

	const value = "example.org/probe.PerCall [scoped value, component module example.org/probe]"
	const handle = "example.org/probe.PerCall [scoped handle, component module example.org/probe]"
	report := runCmd(t, root, hf, "explain", "job proof.job")
	if strings.Count(report, "*example.org/probe.Stamp <-") != 2 || strings.Count(report, value) != 2 || strings.Count(report, handle) != 1 {
		t.Fatal(report)
	}
	p := planQuery(t, root, "", "component", "remove", "--dry-run", component)
	for _, name := range []string{"job proof.job", "rpc proof.rpc", "command proof", "route GET /proof"} {
		p.expect(t, "entry", name, "removed")
	}
	for _, change := range p.Changes {
		if change.Kind == "entry" && (strings.Count(change.Before, value) != 2 || strings.Count(change.Before, handle) != 1) {
			t.Fatalf("preview disagrees with the selected providers: %+v", change)
		}
	}

	runCmd(t, root, hf, "build")
	app := filepath.Join(root, "dist", "app")
	planMust(t, os.Rename(filepath.Join(root, "config"), filepath.Join(root, "alternate")))
	t.Setenv("HF_CONFIG_DIR", "alternate")
	writeTestFile(t, root, "alternate/local.json", `{"app":{"name":"selected"}}`)
	const want = `open 1 selected
command 1 selected
open 2 selected
job 2 selected
release 2
open 3 selected
rpc 3 selected
release 3
open 4 selected
job 4 selected
release 4
open 5 selected
rpc 5 selected
release 5
release 1
done
`
	if out := runCmd(t, root, app, "proof"); out != want {
		t.Fatal(out)
	}
	checkEntryRoute(t, root, app)

	// The live project may have gained a dependency since the preview.
	// Removing its provider must fail and restore the registration.
	writeTestFile(t, root, "modules/app/consumer.go", `package app
import ("context"; "example.org/probe")
//hyperf:command depends
func Depends(context.Context, []string, *probe.Stamp)(string,error){return "",nil}
`)
	before := discoverySnapshot(t, root)
	runCmdFail(t, root, hf, "missing binding for *example.org/probe.Stamp", "component", "remove", component)
	if !maps.Equal(before, discoverySnapshot(t, root)) {
		t.Fatal("failed removal changed application files")
	}
}

func checkEntryRoute(t *testing.T, root, app string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, app, "serve", "127.0.0.1:0")
	cmd.Dir = root
	out, err := cmd.StdoutPipe()
	planMust(t, err)
	planMust(t, cmd.Start())
	defer func() { cancel(); _ = cmd.Wait() }()
	lines := bufio.NewScanner(out)
	if !lines.Scan() || !strings.HasPrefix(lines.Text(), "LISTEN 127.0.0.1:") {
		t.Fatalf("serve: %q, %v", lines.Text(), lines.Err())
	}
	url := "http://" + strings.TrimPrefix(lines.Text(), "LISTEN ") + "/proof"
	client := http.Client{Timeout: 5 * time.Second}
	for _, id := range []string{"1", "2"} {
		res, err := client.Get(url)
		planMust(t, err)
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		planMust(t, err)
		if res.StatusCode != http.StatusOK || string(body) != "http "+id+" selected" {
			t.Fatalf("route: %d %s", res.StatusCode, body)
		}
		for _, want := range []string{"open " + id + " selected", string(body), "release " + id} {
			if !lines.Scan() || lines.Text() != want {
				t.Fatalf("want %q, got %q", want, lines.Text())
			}
		}
	}
}
