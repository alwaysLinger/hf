package aop

import (
	"strings"
	"testing"
)

func TestVariadicTarget(t *testing.T) {
	runWoven(t, `package main
import a "github.com/hyperf/hf/src/aop"

type Adder struct{}
type API interface { Add(...int) int }
func (Adder) Add(xs ...int) int {
	if xs == nil { return -1 }
	if len(xs) == 0 { return 0 }
	xs[0]++
	return xs[0]
}
func trim(p a.Point) {
	xs, ok := a.Arg[[]int](p, "xs")
	if !ok { panic("slice type") }
	if len(xs) > 1 {
		if err := a.SetArg(p, "xs", xs[1:]); err != nil { panic(err) }
	}
	if err := p.Proceed(); err != nil { panic(err) }
}
func check(xs []int) { if len(xs)>1 { panic("replacement not visible") } }
var _ = a.Require(a.Bind(Adder.Add, a.Around(trim, 5), a.Before(check)))

func count(s string, values ...any) int { return len(s)+len(values) }
func replace(values *[]any) { *values = nil }
var _ = a.Require(a.Bind(count, a.Before(replace)))
func main() {
	var obj API = Adder{}
	call := obj.Add
	var xs []int
	if call() != -1 || call(xs...) != -1 || call([]int{}...) != 0 { panic("empty slice") }
	buf := []int{1, 2}
	if call(buf...) != 3 || buf[1] != 3 || call(3,4) != 5 { panic("lost variadic arguments") }
	if count("hi", 1, "x") != 2 { panic("typed replacement") }
}
`)
}

func TestVariadicSkeleton(t *testing.T) {
	t.Chdir(bindingModule(t, "run.go", "package sample\nfunc Run(x ...int) {}\n"))
	got, err := Generate(".", "Run", "before", "Observe", true)
	if err != nil || !strings.Contains(got, "func Observe(x []int)") {
		t.Fatalf("%s: %v", got, err)
	}
}

func TestGenericTargets(t *testing.T) {
	runWoven(t, `package main
import a "github.com/hyperf/hf/src/aop"

type Table[K comparable, V ~[]K] struct{ last V }
type IDs []int
func before[E comparable, S ~[]E](key *E, list S) { *key = list[0] }
func observe[E comparable, S ~[]E](p a.Point) error {
	t, ok := a.Receiver[*Table[E,S]](p)
	if !ok { panic("receiver") }
	xs, ok := a.Arg[[]E](p, "rest")
	if !ok || len(xs) != 1 { panic("variadic") }
	if err := p.Proceed(); err != nil { return err }
	got, ok := a.Result[S](p, 0)
	if !ok || t.last[0] != got[0] || got[1] != xs[0] { panic("result") }
	return nil
}
//hyperf:before before
//hyperf:aspect observe
func (t *Table[I,V]) Put(key I, list V, rest ...I) (V,error) {
	t.last = V{key, rest[0]}
	return t.last, nil
}
func (t Table[K,V]) First() K { return t.last[0] }
var calls int
func count() { calls++ }
var _ = a.Require(a.Bind(a.Match("Table.First", "Zero"), a.Before(count)))

func Zero[T any]() (v T) { return }
func wrap[A any](p a.Point) { _, _ = a.Arg[A](p, "x"); calls++; p.Proceed() }
//hyperf:aspect wrap
func Echo[T any](x T) T { return x }
func main() {
	var t Table[int,IDs]
	if _,err:=t.Put(1,IDs{7},9); err!=nil || t.First()!=7 { panic("int") }
	var s Table[string,[]string]
	if _,err:=s.Put("a",[]string{"b"},"c"); err!=nil || s.First()!="b" { panic("string") }
	if Zero[int]() != 0 || Zero[string]() != "" || Echo(1)!=1 || Echo("a")!="a" || calls!=6 { panic("generic calls") }
}
`)
}

func TestGenericAdviceValidation(t *testing.T) {
	cfg := importConfig(t)
	const src = `package sample
import a "github.com/hyperf/hf/src/aop"
func check[U any](p a.Point) { _,_ = a.Arg[[]U](p, "x") }
//hyperf:aspect check
func Read[T any](x []T) {}
`
	badSource(t, cfg, strings.Replace(src, "U any", "U comparable", 1), "comparable")
	badSource(t, cfg, strings.Replace(src, "U any", "U, V any", 1), "type parameter")
	badSource(t, cfg, strings.Replace(src, "x []T", "x []int", 1), "parameter \"x\" has type")
	badSource(t, cfg, strings.Replace(src, "Read[T any](x []T", "Read(x []int", 1), "type parameter")
}

func TestGenericReceiverConstraintFromOtherFile(t *testing.T) {
	runWoven(t, `package main
import (
	a "github.com/hyperf/hf/src/aop"
	c "context"
)
var _ c.Context
func (b Box[T]) Copy() T { return b.value }
func trace() { calls++ }
func (b Box[c]) Value() c { return b.value }
var _ = a.Require(a.Bind(a.Match("Box.Value", "Box.Copy"), a.Before(trace)))
`, `package main
import other "context"
type Box[T other.Context] struct { value T }
var calls int
func main() {
	ctx := other.Background()
	box := Box[other.Context]{ctx}
	if box.Value() != ctx || box.Copy() != ctx || calls != 2 { panic("wrong constrained receiver") }
}
`)
}

func TestGenericSkeleton(t *testing.T) {
	t.Chdir(bindingModule(t, "store.go", `package sample
type Store[T any] struct{}
func (Store[T]) Save(id int, value T) (T,error) { return value,nil }
`))
	for _, kind := range []string{"before", "after", "guard", "point", "around"} {
		got, err := Generate(".", "Store.Save", kind, "SaveHook", true)
		if err != nil || !strings.Contains(got, `.Match("Store.Save")`) {
			t.Fatalf("%s: %s %v", kind, got, err)
		}
	}
}

func TestGenericBindingSafety(t *testing.T) {
	cfg := importConfig(t)
	badSource(t, cfg, `package sample
import a "github.com/hyperf/hf/src/aop"
type ID interface{ ~int }
type Box[T ID] struct{}
func (Box[ID]) Get() {}
func observe() {}
var _ = a.Bind(a.Match("Box.Get"), a.Before(observe))
`, "shadows its constraint")
	badSource(t, cfg, `package sample
import a "github.com/hyperf/hf/src/aop"
func First[T any](x T) T{return x}
func observe(x string) {}
var _ = a.Bind(First[int], a.Before(observe))
`, "cannot bind")
	badSource(t, cfg, `package sample
import a "github.com/hyperf/hf/src/aop"
type failure struct{}
func (*failure) Error() string { return "denied" }
func guard(v *failure) error { return &failure{} }
func Run[guard interface{ ~*failure; error }](v *failure) error { return nil }
var _ = a.Require(a.Bind(a.Match("Run"), a.Before(guard)))
`, "shadows advice")
	badSource(t, cfg, `package sample
import a "github.com/hyperf/hf/src/aop"
type Box[T any] struct{}
func monitor[U any](p a.Point){ _,_ = a.Receiver[U](p) }
//hyperf:aspect monitor
func (*Box[T]) Get() {}
`, "receiver has type")
	badSource(t, cfg, `package sample
import a "github.com/hyperf/hf/src/aop"
func monitor(p a.Point) {}
func Run[nil any]() {}
var _ = a.Bind(a.Match("Run"), a.Around(monitor))
`, "shadows predeclared nil")
	badSource(t, cfg, `package sample
import a "github.com/hyperf/hf/src/aop"
type Payload int
func audit[U any](p a.Point) {
	type Payload string
	_,_ = a.Arg[map[Payload]U](p, "x")
}
//hyperf:aspect audit
func Run[T any](x map[Payload]T){}
`, "parameter \"x\" has type")
}

func TestGenericPointTypes(t *testing.T) {
	runWoven(t, `package main
import a "github.com/hyperf/hf/src/aop"
type value[T any] struct { v T }
func track[U any](p a.Point) {
	fn, ok := a.Arg[func() U](p,"fn")
	if !ok { panic("function") }
	_, ok = a.Arg[struct{x *value[U]}](p,"x")
	if !ok { panic("struct") }
	_ = fn()
	_ = p.Proceed()
}
//hyperf:aspect track
func Run[hf_arg0 any](fn func() hf_arg0, x struct{x *value[hf_arg0]}) {}
func main(){Run(func() int {return 1},struct{x *value[int]}{})}
`)
}

// A void hook delegating directly to an infallible body needs no error state.
// Nested hooks can still report a missing result, even after an outer write.
func TestNestedVoidPointError(t *testing.T) {
	runWoven(t, `package main
import (
	"errors"
	a "github.com/hyperf/hf/src/aop"
)
func read() int { return 1 }
func skip(p a.Point) {}
func outer(p a.Point) {
	_ = p.Proceed()
	_ = a.SetValue(p, 2)
}
var _ = a.Require(a.Bind(read, a.Around(outer, 2), a.Around(skip, 1)))
func main() {
	defer func(){
		err, _ := recover().(error)
		if !errors.Is(err, a.ErrMissingResult) { panic("missing result was suppressed") }
	}()
	read()
}
`)
}

// Context passed to advice and context replaced by ProceedContext are
// independent. Business arguments may themselves have type Point.
func TestPointSignatures(t *testing.T) {
	runWoven(t, `package main
import (
	"context"
	a "github.com/hyperf/hf/src/aop"
)
type key struct{}
func read(ctx context.Context) error {
	if ctx.Value(key{}) != 2 { panic("context not replaced") }
	return a.ErrStarted
}
func inspect(ctx context.Context, p a.Point) {
	if ctx.Value(key{}) != 1 { panic("lost input context") }
	_ = p.Proceed()
}
func replace(p a.Point) error {
	return p.ProceedContext(context.WithValue(context.Background(), key{}, 2))
}
func typed(p a.Point) error { return a.ErrBinding }
func wrap(point a.Point) error { _, _ = a.Arg[a.Point](point,"p"); return point.Proceed() }
var _ = a.Require(a.Bind(read, a.Around(inspect, 2), a.Around(replace, 1)))
var _ = a.Require(a.Bind(typed, a.Around(wrap)))
func main() {
	if read(context.WithValue(context.Background(), key{}, 1)) != a.ErrStarted { panic("lost error") }
	if typed(a.Point{}) != a.ErrBinding { panic("typed Point") }
}
`)
}
