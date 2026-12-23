package main

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/huangdijia/hyperf-go/src/aspect"
)

// wrapper intercepts calls to Step made on itself. Outer is promoted from
// the embedded target and still runs with the original *target receiver.
type wrapper struct {
	*target
	decorated method
}

func (w wrapper) Step(ctx context.Context, c *call) (string, error) {
	return w.decorated(ctx, c)
}

func TestWrapperMissesSelfCall(t *testing.T) {
	plain, err := newTarget(false)
	if err != nil {
		t.Fatal(err)
	}
	decorated, err := aspect.Bind("step", plain.Step, stepAspect)
	if err != nil {
		t.Fatal(err)
	}
	w := wrapper{plain, decorated}
	injected, err := newTarget(true)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name           string
		failure        error
		outcome        string
		result, thrown any
	}{
		{"ok", nil, "after:ok", "ok", nil},
		{"throw", errors.New("abort"), "catch:abort", nil, "same_exception"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			direct := []string{"before:step", "body", tc.outcome, "finally"}
			self := append([]string{"outer"}, direct...)
			for _, path := range []struct {
				name   string
				invoke method
				want   []string
			}{
				{"plain/direct", plain.Step, []string{"body"}},
				{"plain/self", plain.Outer, []string{"outer", "body"}},
				{"wrapper/direct", w.Step, direct},
				{"wrapper/self", w.Outer, []string{"outer", "body"}},
				{"injected/direct", injected.Step, direct},
				{"injected/self", injected.Outer, self},
			} {
				got := observe(path.invoke, tc.failure)
				t.Log(path.name, got.Trace)
				if !slices.Equal(got.Trace, path.want) || got.Result != tc.result || got.Throw != tc.thrown {
					t.Errorf("%s: got %+v, want %v, %v, %v", path.name, got, path.want, tc.result, tc.thrown)
				}
			}
		})
	}
}

func TestConcurrentCalls(t *testing.T) {
	shared, err := newTarget(true)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			got := observe(shared.Outer, errors.New("abort"))
			if got.Throw != "same_exception" || !slices.Equal(got.Trace, []string{"outer", "before:step", "body", "catch:abort", "finally"}) {
				t.Errorf("bad trace: %+v", got)
			}
		})
	}
	wg.Wait()
}
