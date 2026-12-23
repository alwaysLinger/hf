// Package dag runs a validated dependency graph with bounded concurrency.
package dag

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"strings"
)

// Node requires exactly one callback. Compute receives a private map of direct
// parent results. Shared values inside the map must be immutable or synchronized.
type Node struct {
	Name      string
	DependsOn []string
	Run       func(context.Context) error
	Compute   func(context.Context, map[string]any) (any, error)
}

// PanicError preserves the original panic value and the worker's stack.
type PanicError struct {
	Value any
	Stack []byte
}

func (e *PanicError) Error() string { return fmt.Sprintf("panic: %v", e.Value) }
func (e *PanicError) Unwrap() error { err, _ := e.Value.(error); return err }

// Graph is immutable. Concurrent runs have independent results and limits.
// Callbacks shared across runs must themselves support concurrent calls.
type Graph struct {
	limit    int
	nodes    []Node
	children [][]int
	indegree []int
	roots    []int
}

// New validates the entire graph before any work can run.
func New(limit int, nodes ...Node) (*Graph, error) {
	if limit < 1 || len(nodes) == 0 {
		return nil, errors.New("dag: require positive limit and at least one node")
	}
	g := &Graph{limit: min(limit, len(nodes)), nodes: slices.Clone(nodes), children: make([][]int, len(nodes)), indegree: make([]int, len(nodes))}
	ids := make(map[string]int, len(nodes))
	for i, n := range nodes {
		if strings.TrimSpace(n.Name) == "" || (n.Run == nil) == (n.Compute == nil) {
			return nil, fmt.Errorf("dag: node %q requires a name and exactly one action", n.Name)
		}
		if _, exists := ids[n.Name]; exists {
			return nil, fmt.Errorf("dag: duplicate node %q", n.Name)
		}
		ids[n.Name] = i
	}
	for i, n := range nodes {
		g.nodes[i].DependsOn = slices.Clone(n.DependsOn)
		g.indegree[i] = len(n.DependsOn)
		if len(n.DependsOn) == 0 {
			g.roots = append(g.roots, i)
		}
		seen := make(map[int]bool, len(n.DependsOn))
		for _, p := range n.DependsOn {
			id, ok := ids[p]
			if !ok || id == i || seen[id] {
				return nil, fmt.Errorf("dag: unknown, self or duplicate dependency %q of %q", p, n.Name)
			}
			seen[id] = true
			g.children[id] = append(g.children[id], i)
		}
	}
	// Kahn's algorithm also detects cycles disconnected from valid roots.
	degree := slices.Clone(g.indegree)
	ready := slices.Clone(g.roots)
	for i := 0; i < len(ready); i++ {
		ready = g.advance(ready, degree, ready[i])
	}
	if len(ready) != len(nodes) {
		return nil, errors.New("dag: circular dependencies")
	}
	return g, nil
}

func (g *Graph) advance(ready, degree []int, id int) []int {
	for _, child := range g.children[id] {
		degree[child]--
		if degree[child] == 0 {
			ready = append(ready, child)
		}
	}
	return ready
}

type completion struct {
	id    int
	value any
	err   error
}

// Run returns successfully completed results, including nil for successful
// Run actions. The first error or parent cancellation stops admission, cancels
// siblings and waits for all admitted callbacks. Callbacks must respect ctx.
func (g *Graph) Run(parent context.Context) (map[string]any, error) {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	results := make(map[string]any, len(g.nodes))
	degree := slices.Clone(g.indegree)
	ready := slices.Clone(g.roots)
	done := make(chan completion, g.limit)
	running := 0
	for {
		for len(ready) > 0 && running < g.limit && ctx.Err() == nil {
			id := ready[0]
			ready = ready[1:]
			n := g.nodes[id]
			var inputs map[string]any
			if n.Compute != nil {
				inputs = make(map[string]any, len(n.DependsOn))
				for _, name := range n.DependsOn {
					inputs[name] = results[name]
				}
			}
			running++
			go n.execute(ctx, id, inputs, cancel, done)
		}
		if running == 0 {
			return results, context.Cause(ctx)
		}
		r := <-done
		running--
		if r.err == nil {
			results[g.nodes[r.id].Name] = r.value
			ready = g.advance(ready, degree, r.id)
		}
	}
}

func (n Node) execute(ctx context.Context, id int, inputs map[string]any, cancel context.CancelCauseFunc, done chan<- completion) {
	// The deferred report also prevents a runtime.Goexit in user code from
	// stranding the coordinator.
	r := completion{id: id, err: errors.New("callback exited without returning")}
	defer func() {
		if p := recover(); p != nil {
			r.err = &PanicError{Value: p, Stack: debug.Stack()}
		}
		if r.err != nil {
			cancel(fmt.Errorf("dag node %q: %w", n.Name, r.err))
		}
		done <- r
	}()
	if ctx.Err() != nil {
		r.err = context.Cause(ctx)
		return
	}
	if n.Run != nil {
		r.err = n.Run(ctx)
	} else {
		r.value, r.err = n.Compute(ctx, inputs)
	}
}
