package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const sample = `package app
type Service interface { Submit(int) int }
type Store struct{}
type Core struct{}
//hf:provider
func NewCore(st *Store) *Core { return &Core{} }
//hf:around Audit
func (c *Core) Submit(n int) int { return n+1 }
func Audit(n int, next func(int)int)int{return next(n)}
`

func write(t *testing.T, dir, name, code string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(code), 0644); err != nil {
		t.Fatal(err)
	}
}

func configFor(dir string) options {
	return options{dir: dir, input: "*Store", target: "Service", factory: "Generated"}
}

func example(t *testing.T, src string) options {
	t.Helper()
	o := configFor(t.TempDir())
	write(t, o.dir, "app.go", src)
	return o
}

func TestInvalidGraph(t *testing.T) {
	repo := strings.Replace(sample, "NewCore(st *Store)", "NewCore(r Repo)", 1) + "\ntype Repo struct{}\n"
	cases := []struct{ name, src, want string }{
		{"missing", repo, "Service -> Repo"},
		{"missing_nested", repo + "type DB struct{}\n//hf:provider\nfunc NewRepo(d DB) Repo{return Repo{}}", "Service -> Repo -> DB"},
		{"ambiguous", repo + "//hf:provider\nfunc First()Repo{return Repo{}}\n//hf:provider\nfunc Second()Repo{return Repo{}}", "ambiguous provider: Service -> Repo"},
		{"cycle", repo + "type DB struct{}\n//hf:provider\nfunc NewRepo(d DB)Repo{return Repo{}}\n//hf:provider\nfunc NewDB(r Repo)DB{return DB{}}", "Service -> Repo -> DB -> Repo"},
		{"missing_hook", strings.Replace(sample, "around Audit", "around Unknown", 1), "missing hook Unknown"},
		{"signature", strings.Replace(sample, "func Audit(n int", "func Audit(n string", 1), "signature does not match"},
		{"lost_annotation", strings.Replace(sample, "//hf:around Audit", "", 1), "no protected method"},
		{"orphan", sample + "\n//hf:around Audit\n", "orphan hf directive"},
		{"unknown_directive", strings.Replace(sample, "hf:provider", "hf:provide", 1), "unknown directive"},
		{"unreachable", sample + "\n//hf:around Audit\nfunc (c *Core) Save(n int)int{return n}", "unreachable around"},
		{"duplicate", strings.Replace(sample, "//hf:around Audit", "//hf:around Audit\n//hf:around Audit", 1), "duplicate hook"},
		{"multi_result", strings.Replace(sample, "*Core { return &Core{} }", "(*Core,error) { return &Core{},nil }", 1), "one local result"},
		{"pointer_mismatch", strings.Replace(sample, "*Core { return &Core{} }", "Core { return Core{} }", 1), "missing provider: Service"},
		{"receiver_alias", sample + "func (c *Core) Retry(n int)int{a:=c;return a.Submit(n)}", "self-call"},
		{"method_value", sample + "func (c *Core) Retry(n int)int{f:=c.Submit;return f(n)}", "self-call"},
		{"constructor_alias", sample + "var ctor = NewCore", "raw constructor"},
		{"new_type", sample + "func Bypass() Service{return new(Core)}", "raw type"},
		{"direct_type", sample + "func Inject(c *Core) Service{return c}", "raw type"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opt := example(t, tc.src)
			err := run(opt, false)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
			if _, err = os.Stat(filepath.Join(opt.dir, output)); !os.IsNotExist(err) {
				t.Fatal("invalid input must not produce output")
			}
		})
	}
}

func TestBypassFixtures(t *testing.T) {
	for _, tc := range []struct{ name, want string }{{"selfcall", "self-call"}, {"rawconstructor", "raw constructor"}, {"rawliteral", "raw type"}} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := generate(configFor(filepath.Join("testdata", tc.name)))
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "main.go:") {
				t.Fatal(err)
			}
			t.Log(err)
		})
	}
}

func TestFileSelection(t *testing.T) {
	o := example(t, sample)
	bypass := "package app\nvar exposed=NewCore\n"
	write(t, o.dir, "negative_test.go", bypass)
	write(t, o.dir, "ignored.go", "//go:build ignore\n\n"+bypass)
	write(t, o.dir, "manual.go", bypass)
	if _, err := generate(o); err == nil || !strings.Contains(err.Error(), "manual.go:") {
		t.Fatal(err)
	}
	o.exclude = "manual.go"
	if _, err := generate(o); err != nil {
		t.Fatal(err)
	}
}

func TestCheckDoesNotWrite(t *testing.T) {
	o := example(t, sample)
	outputPath := filepath.Join(o.dir, output)
	if err := run(o, true); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatal(err)
	}
	if _, err := os.Stat(outputPath); !os.IsNotExist(err) {
		t.Fatal("-check unexpectedly wrote file")
	}
	if err := run(o, false); err != nil {
		t.Fatal(err)
	}
	if err := run(o, true); err != nil {
		t.Fatal(err)
	}
	initial, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	write(t, o.dir, "app.go", strings.ReplaceAll(sample, "Audit", "Observe"))
	if err = run(o, true); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatal(err)
	}
	old, err := os.ReadFile(outputPath)
	if err != nil || !bytes.Equal(initial, old) {
		t.Fatal("-check modified output")
	}
	if err = run(o, false); err != nil {
		t.Fatal(err)
	}
	if err = run(o, true); err != nil {
		t.Fatal(err)
	}
	write(t, o.dir, output, "package app // hand written")
	if err = run(o, false); err == nil || !strings.Contains(err.Error(), "hand-written") {
		t.Fatal(err)
	}
}

// Execute the generated graph in an isolated, standard-library-only module.
// One dependency is shared within a graph. A new graph gets a new instance.
func TestPriorityAndTypedChain(t *testing.T) {
	src := `package app
type Store struct{ Count int }
type Repo interface{ ID()int }
type SQL struct{ id int }
func (s *SQL) ID()int{return s.id}
//hf:provider as=Repo
func Fallback() *SQL{panic("wrong provider")}
//hf:provider priority=10 as=Repo
func Preferred(st *Store) *SQL {st.Count++; return &SQL{id:st.Count}}
type Cache struct { repo Repo }
//hf:provider
func NewCache(repo Repo)Cache{return Cache{repo}}
type Service interface {Submit(int)int; Status() int}
type Core struct{r Repo; cache Cache}
//hf:provider
func NewCore(r Repo,c Cache)*Core{return &Core{r,c}}
//hf:around Last priority=1
//hf:around First priority=2
//hf:around Second priority=2
func(c *Core) Submit(n int)int{return n*10+4}
func(c *Core) Status()int{if c.r!=c.cache.repo{panic("not shared")};return c.r.ID()}
func First(n int,next func(int)int)int{if n<0{return 0};return next(n*10+1)}
func Second(n int,next func(int)int)int{return next(n*10+2)}
func Last(n int,next func(int)int)int{return next(n*10+3)}
`
	o := example(t, src)
	if err := run(o, false); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(o.dir, output))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(want), "Skipped Fallback") || !strings.Contains(string(want), "First(2) -> Second(2) -> Last(1)") {
		t.Fatal(string(want))
	}
	write(t, o.dir, "go.mod", "module sample.local/test\n\ngo 1.25.0\n")
	write(t, o.dir, "graph_test.go", `package app
import "testing"
func TestGenerated(t *testing.T){
    st:=&Store{}
    one,two:=Generated(st),Generated(st)
    if one.Status()!=1||two.Status()!=2||st.Count!=2{t.Fatal("wrong lifetime")}
    if v:=one.Submit(0);v!=1234{t.Fatal("wrong order",v)}
    if v:=one.Submit(-1);v!=0{t.Fatal("short circuit failed")}
}`)
	runGeneratedTests(t, o.dir)
}

func runGeneratedTests(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("go", "test", "-buildvcs=false", "-count=1", "-v", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOFLAGS=", "GOTOOLCHAIN=local")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Logf("isolated go test:\n%s", out)
}

// The lint intentionally does not follow receiver values across an interface
// and a second function. Keep this witness separate from the detected cases.
func TestKnownBoundary(t *testing.T) {
	o := configFor(t.TempDir())
	for _, name := range []string{"dispatch.go", "dispatch_test.go"} {
		src, err := os.ReadFile(filepath.Join("testdata", "indirect", name))
		if err != nil {
			t.Fatal(err)
		}
		write(t, o.dir, name, string(src))
	}
	write(t, o.dir, "go.mod", "module sample.local/boundary\n\ngo 1.25.0\n")
	if err := run(o, false); err != nil {
		t.Fatalf("boundary changed, update documented coverage: %v", err)
	}
	if err := run(o, true); err != nil {
		t.Fatal(err)
	}
	runGeneratedTests(t, o.dir)
}

func TestRootPriority(t *testing.T) {
	o := example(t, sample+`
//hf:provider priority=50
func Preferred(st *Store) *Core {return &Core{}}
`)
	result, err := generate(o)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(result), "var raw Service = Preferred(st)") || !strings.Contains(string(result), "Skipped NewCore at priority 0") {
		t.Fatal(string(result))
	}
}

func TestNoFalsePositiveFromLocalShadows(t *testing.T) {
	o := example(t, sample+`
func submit(s Service) int {
    NewCore := func(n int) int { return s.Submit(n) }
    return NewCore(42)
}
`)
	if _, err := generate(o); err != nil {
		t.Fatal(err)
	}
}
