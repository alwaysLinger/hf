package dag_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/huangdijia/hyperf-go/src/dag"
)

func noop(context.Context) error { return nil }
func node(name string, deps ...string) dag.Node {
	return dag.Node{Name: name, DependsOn: deps, Run: noop}
}
func graph(t *testing.T, limit int, nodes ...dag.Node) *dag.Graph {
	t.Helper()
	g, err := dag.New(limit, nodes...)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestPreflight(t *testing.T) {
	if _, err := dag.New(0, node("x")); err == nil {
		t.Fatal("zero limit")
	}
	for i, nodes := range [][]dag.Node{
		{}, {node(" ")}, {{Name: "x"}}, {{Name: "x", Run: noop, Compute: func(context.Context, map[string]any) (any, error) { return nil, nil }}},
		{node("A"), node("A")}, {node("A", "A")}, {node("A", "B")}, {node("A"), node("B", "A", "A")},
		{node("root"), node("A", "B"), node("B", "A")},
	} {
		if _, err := dag.New(2, nodes...); err == nil {
			t.Errorf("invalid graph %d accepted", i)
		}
	}
}

func TestDiamond(t *testing.T) {
	branch := func(name string, delta int) dag.Node {
		return dag.Node{Name: name, DependsOn: []string{"A"}, Compute: func(_ context.Context, in map[string]any) (any, error) {
			v := in["A"].(int)
			delete(in, "A")
			return v + delta, nil
		}}
	}
	deps := []string{"B", "C"}
	nodes := []dag.Node{
		{Name: "D", DependsOn: deps, Compute: func(_ context.Context, in map[string]any) (any, error) {
			if len(in) != 2 {
				return nil, fmt.Errorf("unexpected parents: %v", in)
			}
			return in["B"].(int) + in["C"].(int), nil
		}},
		branch("B", 1), branch("C", 2), {Name: "A", Compute: func(context.Context, map[string]any) (any, error) { return 1, nil }},
	}
	g := graph(t, 2, nodes...)
	deps[0] = "bad"
	nodes[0] = dag.Node{}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			result, err := g.Run(t.Context())
			if err != nil || result["A"] != 1 || result["D"] != 5 {
				t.Errorf("got %v %v", result, err)
			}
		})
	}
	wg.Wait()
}

func TestBoundedAndDrainedOnCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var started, stopped atomic.Int32
		var nodes []dag.Node
		for i := range 10 {
			nodes = append(nodes, dag.Node{Name: fmt.Sprint(i), Run: func(ctx context.Context) error {
				started.Add(1)
				<-ctx.Done()
				stopped.Add(1)
				return ctx.Err()
			}})
		}
		g := graph(t, 2, nodes...)
		done := make(chan error, 1)
		go func() { _, err := g.Run(ctx); done <- err }()
		synctest.Wait()
		if started.Load() != 2 {
			t.Fatalf("active=%d", started.Load())
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) || stopped.Load() != 2 || started.Load() != 2 {
			t.Fatalf("err=%v started=%d stopped=%d", err, started.Load(), stopped.Load())
		}
		if _, err := g.Run(ctx); !errors.Is(err, context.Canceled) || started.Load() != 2 {
			t.Fatal("admitted after cancellation")
		}
	})
}

func TestFailureCancelsSiblingAndSkipsDependent(t *testing.T) {
	sentinel := errors.New("branch failed")
	started := make(chan struct{})
	var child, stopped atomic.Bool
	g := graph(t, 2, node("A"),
		dag.Node{Name: "B", DependsOn: []string{"A"}, Run: func(context.Context) error { <-started; return sentinel }},
		dag.Node{Name: "C", DependsOn: []string{"A"}, Run: func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			stopped.Store(true)
			return context.Cause(ctx)
		}},
		dag.Node{Name: "D", DependsOn: []string{"B", "C"}, Run: func(context.Context) error { child.Store(true); return nil }},
	)
	r, err := g.Run(t.Context())
	_, ok := r["A"]
	if !errors.Is(err, sentinel) || !strings.Contains(err.Error(), "B") || !stopped.Load() || child.Load() || !ok || len(r) != 1 {
		t.Fatalf("result=%v err=%v stopped=%v child=%v", r, err, stopped.Load(), child.Load())
	}
}

func TestPanicAndGoexit(t *testing.T) {
	fault := errors.New("fault")
	g := graph(t, 1, dag.Node{Name: "panic", Run: func(context.Context) error { panic(fault) }})
	_, err := g.Run(t.Context())
	var p *dag.PanicError
	if !errors.As(err, &p) || !errors.Is(err, fault) || len(p.Stack) == 0 {
		t.Fatal(err)
	}
	g = graph(t, 1, dag.Node{Name: "exit", Run: func(context.Context) error { runtime.Goexit(); return nil }})
	if _, err := g.Run(t.Context()); err == nil {
		t.Fatal("silent exit")
	}
}

// A dependent of the fast branch must not wait for the whole layer. This
// topology would block if C waited for unrelated B to finish before starting.
func TestReadyChildStartsWithoutLayerBarrier(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ready := make(chan struct{})
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		g := graph(t, 2, node("A"),
			dag.Node{Name: "B", Run: func(ctx context.Context) error {
				select {
				case <-ready:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}},
			dag.Node{Name: "C", DependsOn: []string{"A"}, Run: func(context.Context) error { close(ready); return nil }},
		)
		if r, e := g.Run(ctx); e != nil || len(r) != 3 {
			t.Fatalf("result=%v error=%v", r, e)
		}
	})
}
