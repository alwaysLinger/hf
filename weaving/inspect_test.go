package weaving

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Compare the proposed chains and wrapper bytes against a real generation.
func TestInspectStates(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	dir := module(t, strings.Replace(valid, "Step trace:10", "Step rules", 1))
	write(t, dir, "rules.go", ruleSource)
	files := []string{"service.go", "rules.go"}
	want := []Binding{
		{Target: "Other.Step", Advice: "self.independent", Priority: 20, File: "rules.go", Line: 17},
		{Target: "T.Legacy", Advice: "trace", Priority: 9, File: "rules.go", Line: 20},
		{Target: "T.Step", Advice: "self.first", Priority: -2, File: "service.go", Line: 10},
		{Target: "T.Step", Advice: "self.second", Priority: -2, File: "service.go", Line: 10},
	}
	check := func(state string, bindings []Binding) {
		t.Helper()
		input := slices.Clone(files)
		got, err := Inspect(dir, files)
		if err != nil || got.State != state || !slices.Equal(got.Bindings, bindings) {
			t.Fatalf("want %s %+v, got %+v, err %v", state, bindings, got, err)
		}
		if !slices.Equal(files, input) {
			t.Fatal("changed caller's selection")
		}
	}
	check("missing", want)
	path := filepath.Join(dir, filename)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("inspection created output: %v", err)
	}
	if err := Generate(dir, false); err != nil {
		t.Fatal(err)
	}
	files = append(files, filename)
	orig := output(t, dir)
	check("current", want)
	check("current", want)
	write(t, dir, "rules.go", strings.Replace(ruleSource, "rule -2 Step", "rule 8 Step", 1))
	want[2], want[3] = want[3], want[2]
	want[2].Priority = 8
	check("stale", want)

	// Only active files are consulted. Ordinary strings and comments are not directives.
	write(t, dir, "plain.go", "package client\n// Example //hyperf:weave\nconst hint = \"//hyperf:weave Step trace:10\"\n")
	files = []string{"plain.go", filename}
	check("orphan", nil)
	check("orphan", nil)
	if output(t, dir) != orig {
		t.Fatal("changed the old wrapper")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	files = []string{"plain.go"}
	check("none", nil)
}

func TestInspectRejectsInvalidInputs(t *testing.T) {
	dir := module(t, strings.Replace(valid, "trace:10", "missing:10", 1))
	reject := func(file, fragment string) {
		t.Helper()
		if _, err := Inspect(dir, []string{file}); err == nil || !strings.Contains(err.Error(), fragment) {
			t.Fatalf("want %q, got %v", fragment, err)
		}
	}
	reject("../service.go", "invalid component source")
	reject("service.go", "missing package advice")
	const manual = "package client\n"
	write(t, dir, "service.go", manual)
	write(t, dir, filename, manual)
	reject("service.go", "unrecognized file")
	if output(t, dir) != manual {
		t.Fatal("changed unrecognized output")
	}
	path := filepath.Join(dir, filename)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("service.go", path); err != nil {
		t.Fatal(err)
	}
	reject("service.go", "non-regular output")
}

func TestInspectMissingRequirement(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "-mod=readonly")
	dir := module(t, valid)
	const mod = "module example.org/client\n\ngo 1.26.0\n"
	write(t, dir, "go.mod", mod)
	if _, err := Inspect(dir, []string{"service.go"}); err == nil || !strings.Contains(err.Error(), aspectPath) {
		t.Fatalf("expected missing %s, got %v", aspectPath, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil || string(data) != mod {
		t.Fatalf("changed go.mod: %q %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "go.sum")); !os.IsNotExist(err) {
		t.Fatalf("unexpected go.sum: %v", err)
	}
}
