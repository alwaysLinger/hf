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
	write("client/main.go", `package main
import "github.com/hyperf/hf/src/catalog"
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
		write("src/catalog/catalog.go", source)
		api, err := inspect(root)
		if err != nil {
			t.Fatal(err)
		}
		return api
	}
	client := func() (string, error) {
		cmd := exec.Command("go", "run", "./client")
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

func TestModuleMoveOnlyAllowsFrameworkIdentity(t *testing.T) {
	for _, path := range []string{"github.com/huangdijia/hyperf-go", "github.com/hyperf/hyperf-go"} {
		before := &surface{modulePath: path, lines: []string{frameworkLine(path), "src\tfunc Start()"}}
		after := &surface{modulePath: module, lines: []string{frameworkLine(module), "src\tfunc Start()"}}
		if err := compatible(before, after); err != nil {
			t.Fatal(err)
		}
		for _, lines := range [][]string{
			{frameworkLine("example.org/unrelated"), "src\tfunc Start()"},
			{frameworkLine(path), "src\tfunc Start()"},
			{frameworkLine(module), "src\tfunc Start(int)"},
			{"src\tfunc Start()"},
		} {
			after.lines = lines
			if compatible(before, after) == nil {
				t.Fatalf("accepted changed declarations: %v", lines)
			}
		}
	}
}

func TestInspectModuleMove(t *testing.T) {
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GONOPROXY", "none")
	const previous = "github.com/hyperf/hyperf-go"
	makeModule := func(path, source, extra string) string {
		t.Helper()
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "src"), 0755); err != nil {
			t.Fatal(err)
		}
		for file, body := range map[string]string{
			"go.mod":     "module " + path + "\n\ngo 1.26.0\n" + extra,
			"src/api.go": "package bundle\n" + source,
		} {
			if err := os.WriteFile(filepath.Join(root, file), []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}
	inspectModule := func(path string) *surface {
		t.Helper()
		api, err := inspect(path)
		if err != nil {
			t.Fatal(err)
		}
		return api
	}
	const source = "type Seal interface { seal() }\nconst Framework = "
	archive := makeModule(previous, source+strconv.Quote(previous), "")
	before := inspectModule(archive)
	after := inspectModule(makeModule(module, source+strconv.Quote(module), ""))
	if err := compatible(before, after); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(before.snapshot(), after.snapshot()) {
		t.Fatal("archived snapshot lost its original module identity")
	}
	mixed := makeModule(module, "import _ "+strconv.Quote(previous+"/src")+"\nconst Current = true",
		"require "+previous+" v0.0.0\nreplace "+previous+" => "+strconv.Quote(filepath.ToSlash(archive))+"\n")
	for path, want := range map[string]string{
		mixed: "mixes framework paths",
		makeModule(module, "const private = true", ""):        "no public packages",
		makeModule(module+"-other", "const Other = true", ""): "unexpected framework module",
	} {
		if _, err := inspect(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("expected %q, got %v", want, err)
		}
	}
}
