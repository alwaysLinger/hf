package aop

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestUseOrder(t *testing.T) {
	runWoven(t, `package main
import (
	"context"
	a "github.com/hyperf/hf/src/aop"
)

var events string
type aspect struct{ name string }
func (s *aspect) Before(ctx context.Context, p a.BeforePoint) error {
	events += s.name+".before "
	key, _ := a.Arg[string](p, "key")
	if key == "stop" { return a.ErrBinding }
	return nil
}
func (s *aspect) Around(ctx context.Context, p a.Point) error {
	events += s.name+".enter "
	defer func(){ events += s.name+".exit " }()
	if s.name == "outer" && p.Proceed() != a.ErrStarted { panic("first attempt") }
	return p.Proceed()
}
func (s *aspect) After(ctx context.Context, p a.AfterPoint) {
	events += s.name+".after "
}
func (s *aspect) Check(p a.BeforePoint) { events += s.name+".check " }
func log() { events += "log " }
func run(ctx context.Context, key string) error {
	events += "body "
	if key == "panic" { panic(key) }
	return a.ErrStarted
}
var outer = &aspect{"outer"}
var inner = &aspect{"inner"}
var _ = a.Require(a.Bind(run, a.Before(log), a.Before(inner.Check), a.Use(inner), a.Use(outer, 1)))

func main() {
	outer, inner = nil, nil // Both Use and explicit method values capture the original instances.
	ctx := context.Background()
	const enter = "outer.before outer.enter "
	const attempt = "log inner.check inner.before inner.enter body inner.exit inner.after "
	const exit = "outer.exit outer.after "
	if run(ctx, "retry") != a.ErrStarted || events != enter+attempt+attempt+exit { panic(events) }
	events = ""
	if run(ctx, "stop") != a.ErrBinding || events != "outer.before outer.after " { panic(events) }
	events = ""
	defer func(){ if recover() != "panic" || events != enter+attempt+exit { panic(events) } }()
	run(ctx, "panic")
}
`)
}

func TestUseImportedMethods(t *testing.T) {
	dir := bindingModule(t, "hooks.go", `package hooks
import (
	"context"
	a "github.com/hyperf/hf/src/aop"
)
type Prefix string
func (s Prefix) Before(ctx context.Context, p a.BeforePoint) {
	key, _ := a.Arg[string](p, "key")
	a.SetArg(p, "key", string(s)+key)
}
func (s Prefix) Around(ctx context.Context, p a.Point) { p.Proceed() }
`)
	const src = `package main
import (
	"context"
	hooks "sample"
	a "github.com/hyperf/hf/src/aop"
)
var prefix = hooks.Prefix("id:")
func read(ctx context.Context, key string) (string, error) { return key, a.ErrBinding }
type tag string
var policy = a.Annotate[tag](a.Use(prefix))
var _ = a.Require(a.Bind(read, policy.With("read")))
func main() {
	prefix = "new:"
	if got, err := read(context.Background(), "42"); got != "id:42" || err != a.ErrBinding { panic(got) }
}
`
	app := filepath.Join(dir, "app")
	if err := os.Mkdir(app, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "main.go"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	plans, err := inspectPlans(dir, nil, "./app")
	if err != nil || len(plans) != 1 {
		t.Fatalf("got %d plans: %v", len(plans), err)
	}
	args := []string{"main.go"}
	if err := plans[0].emit(app, &args, plans[0].targets); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", append([]string{"run"}, args...)...)
	cmd.Dir = app
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run woven app: %v\n%s", err, out)
	}
}
