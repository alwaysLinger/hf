package weaving

import (
	"os/exec"
	"strings"
	"testing"
)

const receiverSource = `package client
import (
	"context"
	"github.com/huangdijia/hyperf-go/src/aspect"
)
type call struct {
	trace []string
	err error
	panicValue any
}
type M = aspect.Method[*call,string]
type key struct{}
type Service struct {
	label string
	allow bool
	trace aspect.Around[*call,string]
}
func (s *Service) guard(name string, next M) M {
	return func(ctx context.Context,in *call)(string,error) {
		in.trace = append(in.trace,s.label+"."+name)
		defer func(){in.trace=append(in.trace,"finally")}()
		if !s.allow{return "denied",nil}
		return next(context.WithValue(ctx,key{},s.label),in)
	}
}
func trace(_ string,next M) M {
	return func(ctx context.Context,in *call)(string,error){
		in.trace=append(in.trace,"package")
		return next(ctx,in)
	}
}
func field(_ string,next M) M {
	return func(ctx context.Context,in *call)(string,error){
		in.trace=append(in.trace,"field")
		v,e:=next(ctx,in)
		if _,err:=next(ctx,in);err!=aspect.ErrNextCalled{panic("unexpected second call")}
		return v,e
	}
}
var target int
//hyperf:weave Run once self.trace:1 self.guard:20 trace:20
func (s *Service) run(ctx context.Context,in *call)(string,error){
	in.trace=append(in.trace,"body")
	if in.panicValue!=nil{panic(in.panicValue)}
	return ctx.Value(key{}).(string),in.err
}
func (s *Service) indirect(ctx context.Context,in *call)(string,error){
	return s.Run(ctx,in)
}
//hyperf:weave Read self.guard:10
func (s *Service) read(ctx context.Context,in *call)(string,error){
	return ctx.Value(key{}).(string),nil
}
`

const receiverCases = `package client
import ("errors"; "slices"; "testing")
func TestService(t *testing.T) {
	ok:=&Service{"public",true,field}
	deny:=&Service{"blocked",false,field}
	for _,failure:=range []error{nil,errors.New("business failure")}{
		c:=&call{err:failure}
		v,e:=ok.indirect(t.Context(),c)
		want:=[]string{"public.Run","package","field","body","finally"}
		if e!=failure || v!="public" || !slices.Equal(c.trace,want){t.Fatal(v,e,c.trace)}
	}
	c:=new(call)
	if v,e:=deny.Run(t.Context(),c);e!=nil || v!="denied" || !slices.Equal(c.trace,[]string{"blocked.Run","finally"}) {
		t.Fatal(v,e,c.trace)
	}
	if v,e:=ok.Read(t.Context(),new(call)); v!="public"||e!=nil { t.Fatal(v,e) }
	if v,e:=(&Service{allow:true}).Run(t.Context(),new(call)); v!=""||e==nil{t.Fatal(v,e)}
	c=&call{panicValue:errors.New("panic")}
	defer func(){
		if recover()!=c.panicValue || !slices.Equal(c.trace,[]string{"public.Run","package","field","body","finally"}) {
			t.Fatal(c.trace)
		}
	}()
	ok.Run(t.Context(),c)
}
`

func TestM15ReceiverAdvice(t *testing.T) {
	dir := module(t, receiverSource)
	for _, check := range []bool{false, true, false} {
		if err := Generate(dir, check); err != nil {
			t.Fatal(err)
		}
	}
	src := output(t, dir)
	if !strings.Contains(src, "target_.run, target_.guard, trace, target_.trace)") ||
		!strings.Contains(src, "target_.read, target_.guard)") {
		t.Fatalf("receiver naming, priority or FIFO error:\n%s", src)
	}
	write(t, dir, "service_test.go", receiverCases)
	cmd := exec.Command("go", "test", "-count=1", ".")
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	t.Log("receiver method, package function and field: priority and FIFO, short circuit, context, error and panic verified")
}

func TestM15InvalidReceiver(t *testing.T) {
	dir := module(t, receiverSource)
	if err := Generate(dir, false); err != nil {
		t.Fatal(err)
	}
	orig := output(t, dir)
	for _, tc := range []struct{ old, new, want string }{
		{"self.guard:20", "self.absent:20", "missing or ambiguous receiver advice"},
		{"self.guard:20", "self.label:20", "checking woven package"},
		{"self.guard:20", "self.guard:20 self.guard:21", "duplicate advice"},
		{"self.guard:20", "self.nested.guard:20", "invalid advice"},
		{"self.guard:20", "self._:20", "invalid advice"},
		{"Read self.guard:10", "Read once", "once requires at least one advice"},
		{"self.guard:20", "self.guard:20 once", "invalid advice"},
	} {
		write(t, dir, "service.go", strings.Replace(receiverSource, tc.old, tc.new, 1))
		if err := Generate(dir, false); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: want %q got %v", tc.new, tc.want, err)
		}
		if output(t, dir) != orig {
			t.Fatalf("rejected %s replaced the last good wrapper", tc.new)
		}
	}
	t.Log("invalid receiver declarations rejected with previous wrapper intact")
}
