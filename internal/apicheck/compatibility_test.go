package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// source and client compile as distinct Go packages. Keep the consumer fixed
// so both source incompatibilities and silent changes to positional values
// are demonstrated with the real compiler.
func TestM17APICompatibility(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GONOPROXY", "none")
	t.Setenv("CGO_ENABLED", "0")
	root := t.TempDir()
	write := func(file, data string) {
		t.Helper()
		p := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module "+module+"\n\ngo 1.26.0\n")
	write("testdata/client/main.go", `package main
import "github.com/hyperf/hf/catalog"
type reader struct{}
func (reader) Read() {}
var _ catalog.Store = reader{}
var _ func(int) = catalog.Put
var _ = catalog.Name
var _ = map[catalog.Key]int{}
func main() {
	v := catalog.Item{7, 2}
	println(v.ID, v.Units)
}
`)
	const baseline = `package catalog
type Item struct{ ID, Units int }
type Key struct{ inner int }
type source interface { Read() }
type Store interface { source }
func Put(int) {}
const Name = "catalog"
`
	load := func(source string) *surface {
		t.Helper()
		write("catalog/catalog.go", source)
		api, err := inspect(root)
		if err != nil {
			t.Fatal(err)
		}
		return api
	}
	client := func() (string, error) {
		cmd := exec.Command("go", "run", "./testdata/client")
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	before := load(baseline)
	if out, err := client(); err != nil || out != "7 2" {
		t.Fatalf("invalid baseline consumer: %q (%v)", out, err)
	}
	for _, tc := range []struct {
		name, from, to, diagnostic, output string
		sameSnapshot                       bool
	}{
		{"additive", "func Put", "func List() {}\nfunc Put", "", "7 2", false},
		{"remove", `const Name = "catalog"`, "", "removed or changed:", "", false},
		{"signature", "Put(int)", "Put(string)", "func Put(int)", "", false},
		{"interface", "interface { source }", "interface { source; Write() }", "interface methods Store", "", false},
		{"embedded", "Read()", "Read(); Write()", "interface methods Store", "", true},
		{"append", "ID, Units int", "ID, Units, Reserved int", "positional fields Item", "", false},
		{"private", "ID, Units int", "ID, Units, reserved int", "positional fields Item", "", true},
		{"reorder", "ID, Units int", "Units, ID int", "ID, Units -> Units, ID", "2 7", true},
		{"comparable", "inner int", "inner []int", "comparable Key", "", true},
		{"rename", "package catalog", "package renamed", "package name", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			after := load(strings.Replace(baseline, tc.from, tc.to, 1))
			if bytes.Equal(before.snapshot(), after.snapshot()) != tc.sameSnapshot {
				t.Fatalf("unexpected legacy snapshot difference:\n%s\n%s", before.snapshot(), after.snapshot())
			}
			err := compatible(before, after)
			if tc.diagnostic == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatalf("expected %q, got %v", tc.diagnostic, err)
			}
			out, buildErr := client()
			if tc.output == "" {
				if buildErr == nil || !strings.Contains(out, "client/main.go:") {
					t.Fatalf("expected old client compile failure: %q (%v)", out, buildErr)
				}
			} else if buildErr != nil || out != tc.output {
				t.Fatalf("unexpected old client result: %q (%v)", out, buildErr)
			}
		})
	}
	if !t.Failed() {
		t.Log("old consumer: additive change accepted, 9 breaking changes rejected, silent positional swap 7 2 -> 2 7 detected")
	}
}

const (
	firstModule  = "example.org/first/project"
	secondModule = "example.org/second/project"
)

func testHistory() moduleHistory {
	return moduleHistory{
		revisions: map[string]string{moduleDigest(firstModule): "one", moduleDigest(secondModule): "two"},
		readMod: func(revision string) ([]byte, error) {
			path := map[string]string{"one": firstModule, "two": secondModule}[revision]
			return []byte("module " + path + "\n"), nil
		},
	}
}

func TestModulePins(t *testing.T) {
	h := testHistory()
	h.readMod = func(string) ([]byte, error) { t.Fatal("unexpected history lookup"); return nil, nil }
	if err := h.verify(module); err != nil {
		t.Fatal(err)
	}
	if err := h.verify(firstModule + "-other"); err == nil {
		t.Fatal("accepted unpinned module")
	}
	h.readMod = func(string) ([]byte, error) { return nil, os.ErrNotExist }
	if err := h.verify(firstModule); err == nil {
		t.Fatal("accepted missing history")
	}
	h.readMod = func(string) ([]byte, error) { return []byte("module " + secondModule), nil }
	if err := h.verify(firstModule); err == nil {
		t.Fatal("accepted different historical identity")
	}
}

func TestModuleMoveOnlyAllowsFrameworkIdentity(t *testing.T) {
	history := testHistory()
	for _, path := range []string{firstModule, secondModule} {
		before := &surface{modulePath: path, lines: []string{frameworkLine(path), ".\tfunc Start()"}}
		after := &surface{modulePath: module, lines: []string{frameworkLine(module), ".\tfunc Start()"}}
		if compatible(before, after) == nil {
			t.Fatal("accepted unpinned module in framework comparison")
		}
		if err := history.compatible(before, after); err != nil {
			t.Fatal(err)
		}
		for _, lines := range [][]string{
			{frameworkLine("example.org/unrelated"), ".\tfunc Start()"},
			{frameworkLine(path), ".\tfunc Start()"},
			{frameworkLine(module), ".\tfunc Start(int)"},
			{".\tfunc Start()"},
		} {
			after.lines = lines
			if history.compatible(before, after) == nil {
				t.Fatalf("accepted changed declarations: %v", lines)
			}
		}
	}
}

func TestInspectModuleMove(t *testing.T) {
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GONOPROXY", "none")
	history := testHistory()
	makeModule := func(path, source, extra string) string {
		t.Helper()
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "src"), 0755); err != nil {
			t.Fatal(err)
		}
		for file, body := range map[string]string{
			"go.mod":        "module " + path + "\n\ngo 1.26.0\n" + extra,
			"src/bundle.go": "package bundle\n" + source,
		} {
			if err := os.WriteFile(filepath.Join(root, file), []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}
	inspectModule := func(path string) *surface {
		t.Helper()
		api, err := history.inspect(path)
		if err != nil {
			t.Fatal(err)
		}
		return api
	}
	const source = "type Seal interface { seal() }\nconst Framework = "
	archive := makeModule(firstModule, source+strconv.Quote(firstModule), "")
	before := inspectModule(archive)
	after := inspectModule(makeModule(module, source+strconv.Quote(module), ""))
	if err := history.compatible(before, after); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(before.snapshot(), after.snapshot()) {
		t.Fatal("archived snapshot lost its original module identity")
	}
	mixed := func(root, dep string) string {
		t.Helper()
		target := makeModule(dep, "const Other = true", "")
		return makeModule(root, "import _ "+strconv.Quote(dep+"/src")+"\nconst Current = true",
			"require "+dep+" v0.0.0\nreplace "+dep+" => "+strconv.Quote(filepath.ToSlash(target))+"\n")
	}
	inspectModule(mixed(module, firstModule+"-other"))
	for path, want := range map[string]string{
		mixed(module, firstModule):                            "mixes framework paths",
		mixed(firstModule, module):                            "mixes framework paths",
		mixed(firstModule, secondModule):                      "mixes framework paths",
		mixed(secondModule, firstModule+"/extra"):             "mixes framework paths",
		makeModule(module, "const private = true", ""):        "no public packages",
		makeModule(module+"-other", "const Other = true", ""): "unexpected framework module",
	} {
		if _, err := history.inspect(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("expected %q, got %v", want, err)
		}
	}
}

// The old snapshot must still hash to the published bytes. Comparing it with
// the current tree permits only the source prefix and bundle package rename.
func TestLayoutMove(t *testing.T) {
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GONOPROXY", "none")
	load := func(prefix, name, child, field string) *surface {
		t.Helper()
		root := t.TempDir()
		for path, contents := range map[string]string{
			"go.mod": "module " + module + "\n\ngo 1.26.0\n",
			prefix + "bundle.go": "package " + name + "\nimport \"" + module + "/" + prefix + child + "\"\n" +
				"const Framework = \"" + module + "\"\ntype Seal interface { seal(" + child + ".ID) }\n",
			prefix + child + "/item.go": "package " + child + "\ntype ID int\ntype Item struct { " + field + " int }\n",
		} {
			path = filepath.Join(root, path)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
				t.Fatal(err)
			}
		}
		api, err := inspect(root)
		if err != nil {
			t.Fatal(err)
		}
		return api
	}
	before := load("src/", "bundle", "catalog", "ID")
	after := load("", "hf", "catalog", "ID")
	if err := compatible(before, after); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		api         *surface
		root, child string
	}{
		{before, "src", "src/catalog"}, {after, ".", "catalog"},
	} {
		snapshot := string(check.api.snapshot())
		if !strings.HasPrefix(snapshot, check.root+"\tconst Framework ") ||
			!strings.Contains(snapshot, "\n"+check.child+"\tfield Item.ID int\n") {
			t.Fatal(snapshot)
		}
	}
	for _, candidate := range []*surface{
		load("", "bundle", "catalog", "ID"),
		load("", "other", "catalog", "ID"),
		load("", "hf", "renamed", "ID"),
		load("", "hf", "catalog", "Other"),
	} {
		if compatible(before, candidate) == nil {
			t.Fatalf("unexpected match: %s", candidate.snapshot())
		}
	}
}
