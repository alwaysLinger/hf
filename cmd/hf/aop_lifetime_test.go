package main

import (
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
