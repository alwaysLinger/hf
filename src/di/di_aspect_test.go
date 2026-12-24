package di

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/huangdijia/hyperf-go/src/aspect"
)

type parityInput struct {
	DI  [][2]string `json:"di"`
	AOP [][2]string `json:"aop"`
}

type rootObservation struct {
	ID     int  `json:"id"`
	Shared bool `json:"shared"`
}

type callObservation struct {
	Value string   `json:"value"`
	Steps []string `json:"steps"`
}

type parityOutput struct {
	DI  []rootObservation `json:"di"`
	AOP []callObservation `json:"aop"`
}

func TestM19DIAspectParity(t *testing.T) {
	input := parityInput{
		DI: [][2]string{
			{"get", "interface"}, {"get", "concrete"}, {"get", "interface"}, {"get", "concrete"},
			{"make", "interface"}, {"get", "interface"}, {"make", "concrete"}, {"get", "concrete"},
			{"make", "interface"}, {"make", "concrete"},
		},
		AOP: [][2]string{
			{"readOne", "42"}, {"readOne", "private"}, {"readAll", "private"},
			{"write", "private"}, {"readOne", ""}, {"readOne", "42"},
		},
	}
	got := parityOutput{observeRoots(t, input.DI), observeCalls(t, input.AOP)}
	for i, id := range []int{1, 2, 1, 2, 3, 1, 4, 2, 5, 6} {
		if root := got.DI[i]; root.ID != id || !root.Shared {
			t.Fatalf("DI operation %d %v: %+v", i+1, input.DI[i], root)
		}
	}
	one := func(key string) callObservation {
		return callObservation{"one:tenant/" + key, []string{"prefix.before", "guard:tenant/" + key, "body", "prefix.after"}}
	}
	want := []callObservation{
		one("42"),
		{"denied", []string{"prefix.before", "guard:tenant/private", "prefix.after"}},
		{"all:tenant/private", []string{"prefix.before", "body", "prefix.after"}},
		{"write:private", []string{"body"}},
		one(""), one("42"),
	}
	if !reflect.DeepEqual(got.AOP, want) {
		t.Fatalf("Go AOP: %+v, want %+v", got.AOP, want)
	}
	if os.Getenv("M19_PHP") != "1" {
		t.Log("Go assertions passed, set M19_PHP=1 for the Hyperf reference")
		return
	}
	php := hyperfObservations(t, input)
	if !reflect.DeepEqual(got.DI, php.DI) || !reflect.DeepEqual(got.AOP, php.AOP) {
		t.Fatalf("Go %+v\nHyperf %+v", got, php)
	}
	t.Logf("M19 DI parity: %d operations matched, 6 distinct roots, 1 shared dependency", len(got.DI))
	t.Logf("M19 AOP parity: %d calls matched, including rewritten arguments and ordered traces", len(got.AOP))
}

func observeRoots(t *testing.T, ops [][2]string) []rootObservation {
	t.Helper()
	c, err := Build(BindSeparate[namedService, *namedImplementation], func(r *Registry) error {
		return Provide(r, func(c *Container) (*namedImplementation, error) {
			dep, err := Get[*int](c)
			return &namedImplementation{dep}, err
		})
	}, func(r *Registry) error {
		return Provide(r, func(*Container) (*int, error) { return new(int), nil })
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	shared, err := Get[*int](c)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[namedService]int)
	var out []rootObservation
	for _, op := range ops {
		var root namedService
		switch op {
		case [2]string{"get", "interface"}:
			root, err = Get[namedService](c)
		case [2]string{"get", "concrete"}:
			root, err = Get[*namedImplementation](c)
		case [2]string{"make", "interface"}:
			root, err = Make[namedService](c)
		case [2]string{"make", "concrete"}:
			root, err = Make[*namedImplementation](c)
		default:
			t.Fatalf("unexpected DI operation %v", op)
		}
		if err != nil {
			t.Fatal(err)
		}
		if seen[root] == 0 {
			seen[root] = len(seen) + 1
		}
		out = append(out, rootObservation{seen[root], root.(*namedImplementation).shared == shared})
	}
	return out
}

func observeCalls(t *testing.T, calls [][2]string) []callObservation {
	t.Helper()
	type method = aspect.Method[string, string]
	var steps []string
	guard := func(_ string, next method) method {
		return func(ctx context.Context, key string) (string, error) {
			steps = append(steps, "guard:"+key)
			if key == "tenant/private" {
				return "denied", nil
			}
			return next(ctx, key)
		}
	}
	prefix := func(_ string, next method) method {
		return func(ctx context.Context, key string) (string, error) {
			steps = append(steps, "prefix.before")
			defer func() { steps = append(steps, "prefix.after") }()
			return next(ctx, "tenant/"+key)
		}
	}
	rules := []aspect.Rule[string, string]{
		{Methods: []string{"readOne"}, Priority: 10, Advice: guard},
		{Methods: []string{"read*", "readOne"}, Priority: 100, Advice: prefix},
	}
	methods := make(map[string]method)
	for name, label := range map[string]string{"readOne": "one", "readAll": "all", "write": "write"} {
		fn, err := aspect.BindRules(name, func(_ context.Context, key string) (string, error) {
			steps = append(steps, "body")
			return label + ":" + key, nil
		}, rules...)
		if err != nil {
			t.Fatal(err)
		}
		methods[name] = fn
	}
	var out []callObservation
	for _, call := range calls {
		steps = nil
		value, err := methods[call[0]](t.Context(), call[1])
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, callObservation{value, steps})
	}
	return out
}

func hyperfObservations(t *testing.T, input parityInput) parityOutput {
	t.Helper()
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("HYPERF_PHP_HOME must be absolute")
	}
	project := t.TempDir()
	if err := os.CopyFS(project, os.DirFS("../fixtures/m19/di")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"composer.json", "composer.lock"} {
		data, err := os.ReadFile(filepath.Join(home, "root", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(project, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(home, "root", "vendor"), filepath.Join(project, "vendor")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(project, "runtime"), 0700); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "-d", "swoole.use_shortname=Off", "probe.php")
	cmd.Dir = project
	cmd.Stdin = bytes.NewReader(payload)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Hyperf: %v %s", err, out)
	}
	var result parityOutput
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("invalid reference: %v %s", err, out)
	}
	return result
}
