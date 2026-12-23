package main

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/huangdijia/hyperf-go/src/weaving/example"
)

func want(prefix string, failure bool) observation {
	var trace []string
	if prefix != "" {
		trace = append(trace, prefix)
	}
	trace = append(trace, "policy.before:Step", "audit.before:Step", "body")
	if failure {
		trace = append(trace, "audit.catch:abort", "audit.finally", "policy.catch:abort", "policy.finally")
		return observation{Trace: trace, Throw: "same_exception"}
	}
	trace = append(trace, "audit.after:ok", "audit.finally", "policy.after:ok", "policy.finally")
	return observation{Trace: trace, Result: "ok"}
}

func TestAllRoutes(t *testing.T) {
	got, err := run()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 16 {
		t.Fatal(len(got))
	}
	for _, owner := range []string{"container", "new"} {
		for _, route := range []struct{ name, prefix string }{
			{"direct", ""}, {"self", "outer"}, {"external", "external"}, {"job", "job"},
		} {
			for _, state := range []string{"ok", "throw"} {
				expected := row{owner + "_" + route.name + "_" + state, want(route.prefix, state == "throw")}
				if !reflect.DeepEqual(got[0], expected) {
					t.Errorf("got %#v, want %#v", got[0], expected)
				}
				got = got[1:]
			}
		}
	}
}

func TestSharedReceiver(t *testing.T) {
	subject := new(example.Target)
	var wg sync.WaitGroup
	for i := range 64 {
		wg.Go(func() {
			var failure error
			if i%2 == 0 {
				failure = errors.New("abort")
			}
			got := observe(subject.Outer, failure)
			if !reflect.DeepEqual(got, want("outer", failure != nil)) {
				t.Errorf("call %d: %#v", i, got)
			}
		})
	}
	wg.Wait()
}
