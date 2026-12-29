package weaving

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const ruleDir = "../fixtures/m20/aop"

type callResult struct {
	Value, Error string
	Steps        []string
}

func executeRules(t *testing.T, dir string, input []byte, command string, args ...string) []callResult {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), command, args...)
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(input)
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v: %s", command, err, data)
	}
	var rows []callResult
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatalf("unexpected %s response: %v: %s", command, err, data)
	}
	return rows
}

func phpRules(t *testing.T, input []byte) []callResult {
	t.Helper()
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("set an absolute HYPERF_PHP_HOME")
	}
	project := t.TempDir()
	if err := os.CopyFS(project, os.DirFS(ruleDir)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"composer.json", "composer.lock"} {
		data, err := os.ReadFile(filepath.Join(home, "root", name))
		if err != nil {
			t.Fatal(err)
		}
		write(t, project, name, string(data))
	}
	if err := os.Symlink(filepath.Join(home, "root", "vendor"), filepath.Join(project, "vendor")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(project, "runtime"), 0700); err != nil {
		t.Fatal(err)
	}
	return executeRules(t, project, input, filepath.Join(home, "bin", "php"), "-d", "swoole.use_shortname=Off", "probe.php")
}

func TestM20RuleCalls(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	source, err := os.ReadFile(filepath.Join(ruleDir, "service.go.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	dir := module(t, string(source))
	if err := Generate(dir, false); err != nil {
		t.Fatal(err)
	}
	if err := Generate(dir, true); err != nil {
		t.Fatal(err)
	}
	if err := CheckComponent(dir, dir, []string{"service.go", filename}); err != nil {
		t.Fatal(err)
	}
	cases := [][2]string{
		{"ReadOne", "42"}, {"ReadOne", "private"}, {"ReadOne", "fail"},
		{"ReadThrough", "42"}, {"ReadThrough", "private"}, {"ReadThrough", "fail"},
		{"Status", "private"},
	}
	input, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	want := []callResult{
		{"item:42", "", []string{"before:ReadOne", "guard", "read", "after:ReadOne"}},
		{"denied", "", []string{"before:ReadOne", "guard", "after:ReadOne"}},
		{"", "failed", []string{"before:ReadOne", "guard", "read", "after:ReadOne"}},
		{"item:42", "", []string{"before:ReadThrough", "through", "before:ReadOne", "guard", "read", "after:ReadOne", "after:ReadThrough"}},
		{"denied", "", []string{"before:ReadThrough", "through", "before:ReadOne", "guard", "after:ReadOne", "after:ReadThrough"}},
		{"", "failed", []string{"before:ReadThrough", "through", "before:ReadOne", "guard", "read", "after:ReadOne", "after:ReadThrough"}},
		{"private", "", []string{"status"}},
	}
	got := executeRules(t, dir, input, "go", "run", "-mod=readonly", "-race", ".")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("generated calls: got %+v want %+v", got, want)
	}
	t.Logf("M20 AOP: %d generated calls matched", len(got))
	if os.Getenv("M20_PHP") == "1" {
		actual := phpRules(t, input)
		if !reflect.DeepEqual(actual, got) {
			t.Fatalf("Hyperf %+v Go %+v", actual, got)
		}
		t.Logf("M20 AOP PHP parity: %d calls matched", len(actual))
	}
}

const ruleSource = `package client

import "context"

//hyperf:weave rule -2 *ep Step
func (t *T) first(_ string, next M) M { return next }

//hyperf:weave rule -2 Step
func (t *T) second(_ string, next M) M { return next }

type Other struct{}

//hyperf:weave rule 20 Step
func (o *Other) independent(_ string, next M) M { return next }

//hyperf:weave Step rules
func (o *Other) run(context.Context,int)(int,error) { return 1,nil }

//hyperf:weave Legacy once trace:9
func (t *T) bare(context.Context,int)(int,error) { return 2,nil }
`

func TestM20RuleValidation(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	root := strings.Replace(valid, "Step trace:10", "Step rules", 1)
	dir := module(t, root)
	write(t, dir, "rules.go", ruleSource)
	if err := Generate(dir, false); err != nil {
		t.Fatal(err)
	}
	old := output(t, dir)
	for _, fragment := range []string{".step, target.first, target.second)", ".run, target.independent)", ".bare, trace)"} {
		if !strings.Contains(old, fragment) {
			t.Fatalf("wrong receiver, order, overlap or legacy output: %s", old)
		}
	}
	for _, tc := range []struct{ from, to, err string }{
		{"rule -2 Step", "rule -2", "expected"},
		{"rule -2 Step", "rule high Step", "invalid rule priority"},
		{"rule -2 Step", "rule 8 Step?", "invalid method pattern"},
		{"rule -2 Step", "rule 8 OnlyLegacy", "unused receiver rule"},
		{"rule -2 Step", "rule 8 Legacy", "unused receiver rule"},
		{"Step rules", "Step rules trace:10", "cannot be combined"},
		{"Step rules", "Miss rules", "no matching receiver rule"},
		{"(o *Other) independent", "(o Other) independent", "no matching receiver rule"},
		{"first(_ string", "first(_ int", "checking woven package"},
		{"return 1,nil", "return o.run(context.Background(),1)", "bypasses advice"},
	} {
		fixture := strings.Replace(ruleSource, tc.from, tc.to, 1)
		write(t, dir, "rules.go", fixture)
		if err := Generate(dir, false); err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Fatalf("%q: want %q got %v", tc.to, tc.err, err)
		}
		if output(t, dir) != old {
			t.Fatalf("invalid %s damaged prior output", tc.to)
		}
	}
	write(t, dir, "rules.go", strings.Replace(ruleSource, "rule -2 Step", "rule 30 Step", 1))
	if err := Generate(dir, true); err == nil || !strings.Contains(err.Error(), "stale") || output(t, dir) != old {
		t.Fatalf("missed a priority change: %v", err)
	}
	t.Log("M20 AOP: receiver isolation, FIFO, legacy output, stale and invalid rules checked")
}
