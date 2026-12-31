package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An optimizer can elide a write in a dead branch. That edit must still
// invalidate a caller compiled when the deferred helper was read-only.
func TestAOPDeferredHelperStamp(t *testing.T) {
	bin, dir, ext := aopPolicyModules(t)
	writeTestFile(t, dir, "main.go", `package main
import (
 "context"
 "example.org/policy"
 a "github.com/hyperf/hf/aop"
)
func run() {}
func trace(_ context.Context, p a.Point) error {
 defer policy.Read(p)
 return p.Proceed()
}
var _ = a.Require(a.Weave(run, a.WithAspect(a.Func(trace))))
func main() { run() }
`)
	const src = `package policy
import a "github.com/hyperf/hf/aop"
//go:noinline
func Read(p a.Point) {
 if false { _ = p.Meta() }
}
`
	writeTestFile(t, ext, "policy.go", src)
	runCmd(t, dir, bin, "go", "build", ".")
	writeTestFile(t, ext, "policy.go", strings.Replace(src, "p.Meta()", "p.Proceed()", 1))
	runCmdFail(t, dir, bin, "cannot defer Proceed", "go", "build", ".")
}

// The consumer checks a deferred helper imported only by its aspect. When
// that helper changes, the aspect's own source and public API stay the same.
func TestAOPTransitiveDeferredHelperStamp(t *testing.T) {
	bin, dir, ext := aopPolicyModules(t)
	const app = `package main
import (
 "example.org/app/trace"
 a "github.com/hyperf/hf/aop"
)
func run() string { return "ok" }
var _ = a.Require(a.Weave(run, a.WithAspect(a.Func(trace.Wrap))))
func main() { println(run()) }
`
	const aspect = `package trace
import (
 "context"
 "example.org/policy"
 a "github.com/hyperf/hf/aop"
)
func Wrap(_ context.Context, p a.Point) error {
 defer policy.Log(p)
 return p.Proceed()
}
`
	const helper = `package policy
import a "github.com/hyperf/hf/aop"
func Log(p a.Point) { defer println("logged"); _ = p.Meta() }
`
	for _, tc := range []struct{ module, root string }{
		{"example.org/app", dir}, {"example.org/policy", ext},
	} {
		t.Run(tc.module, func(t *testing.T) {
			if err := os.Mkdir(filepath.Join(tc.root, "trace"), 0755); err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, dir, "main.go", strings.Replace(app, "example.org/app", tc.module, 1))
			writeTestFile(t, tc.root, "trace/trace.go", aspect)
			writeTestFile(t, ext, "log.go", helper)
			if out := runCmd(t, dir, bin, "go", "run", "."); strings.TrimSpace(out) != "logged\nok" {
				t.Fatal(out)
			}
			for _, change := range []struct{ body, want string }{
				{`a.SetValue(p, "late")`, "cannot defer SetValue"},
				{"_ = p.Proceed()", "cannot defer Proceed"},
			} {
				writeTestFile(t, ext, "log.go", strings.Replace(helper, "_ = p.Meta()", change.body, 1))
				runCmdFail(t, dir, bin, change.want, "go", "run", ".")
			}
			writeTestFile(t, ext, "log.go", helper)
			if out := runCmd(t, dir, bin, "go", "run", "."); strings.TrimSpace(out) != "logged\nok" {
				t.Fatal(out)
			}
		})
	}
}
