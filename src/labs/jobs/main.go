package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"sync/atomic"
	"time"
)

type graph map[string][]string

var cycle = errors.New("cycle")

func levels(deps graph) ([][]string, error) {
	done := map[string]bool{}
	var levels [][]string
	for len(done) < len(deps) {
		var layer []string
		for v, parents := range deps {
			ready := !done[v]
			for _, p := range parents {
				if _, ok := deps[p]; !ok {
					return nil, errors.New("missing parent")
				}
				ready = ready && done[p]
			}
			if ready {
				layer = append(layer, v)
			}
		}
		if len(layer) == 0 {
			return nil, cycle
		}
		for _, v := range layer {
			done[v] = true
		}
		levels = append(levels, layer)
	}
	return levels, nil
}

type result struct {
	k     string
	value int
	err   error
}

func run(ctx context.Context, deps graph, job func(context.Context, string, map[string]int) (int, error)) (map[string]int, error) {
	ls, e := levels(deps)
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := map[string]int{}
	for _, l := range ls {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		ch := make(chan result, len(l))
		for _, v := range l {
			go func() { x, err := job(ctx, v, out); ch <- result{v, x, err} }()
		}
		var batch []result
		for range l {
			r := <-ch
			if r.err != nil && e == nil {
				e = r.err
				cancel()
			}
			batch = append(batch, r)
		}
		if e != nil {
			return out, e
		}
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		for _, r := range batch {
			out[r.k] = r.value
		}
	}
	return out, nil
}
func task(mode string) (string, bool, bool) {
	timeout := time.Second
	if mode == "late" || mode == "cancel" {
		timeout = time.Millisecond * 25
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var effect atomic.Bool
	done := make(chan string, 1)
	go func() {
		switch mode {
		case "error":
			done <- "task-fault"
			return
		case "late":
			time.Sleep(150 * time.Millisecond)
			effect.Store(true)
		case "cancel":
			select {
			case <-ctx.Done():
				done <- "canceled"
				return
			case <-time.After(time.Millisecond * 150):
				effect.Store(true)
			}
		}
		done <- "ok"
	}()
	select {
	case <-ctx.Done():
		now := effect.Load()
		<-done
		return "timeout", now, effect.Load()
	case r := <-done:
		if ctx.Err() != nil {
			r = "timeout"
		}
		return r, false, effect.Load()
	}
}
func main() {
	out := map[string]any{"go": runtime.Version()}
	for _, m := range []string{"ok", "error", "late", "cancel"} {
		v, a, b := task(m)
		out[m] = []any{v, a, b}
	}
	deps := graph{"A": {}, "B": {"A"}, "C": {"A"}, "D": {"B", "C"}}
	var live, peak atomic.Int32
	barrier := make(chan struct{})
	x, e := run(context.Background(), deps, func(ctx context.Context, k string, r map[string]int) (int, error) {
		switch k {
		case "A":
			return 1, nil
		case "D":
			return r["B"] + r["C"], nil
		default:
			if live.Add(1) == 2 {
				peak.Store(2)
				close(barrier)
			}
			defer live.Add(-1)
			<-barrier
			if k == "B" {
				return r["A"] + 1, nil
			}
			return r["A"] + 2, nil
		}
	})
	if e != nil {
		panic(e)
	}
	out["diamond"] = x
	out["peak"] = peak.Load()
	_, e = levels(graph{"A": {"A"}})
	out["self_rejected"] = errors.Is(e, cycle)
	_, e = levels(graph{"A": {"B"}, "B": {"A"}})
	out["cycle_rejected"] = errors.Is(e, cycle)
	var stopped, child atomic.Bool
	_, e = run(context.Background(), deps, func(ctx context.Context, k string, r map[string]int) (int, error) {
		switch k {
		case "B":
			return 0, errors.New("dag-fault")
		case "C":
			<-ctx.Done()
			stopped.Store(true)
			return 0, ctx.Err()
		case "D":
			child.Store(true)
		}
		return 1, nil
	})
	out["failure"] = e.Error()
	out["sibling_canceled"] = stopped.Load()
	out["child_started"] = child.Load()
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		panic(err)
	}
}
