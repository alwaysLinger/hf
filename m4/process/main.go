package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
)

// Registration/cleanup is serialized by the supervisor.
type manager struct {
	running bool
	jobs    []func()
}

func (m *manager) register(f func()) bool {
	if m.running {
		return false
	}
	m.jobs = append(m.jobs, f)
	return true
}
func (m *manager) clear() { m.jobs = nil }

type memory struct {
	a    atomic.Int64
	l    sync.Mutex
	rows map[string]int64
}

func newMemory() *memory { return &memory{rows: make(map[string]int64)} }
func (m *memory) worker() {
	for i := 0; i < 500; i++ {
		m.a.Add(1)
		m.l.Lock()
		m.rows["total"]++
		m.l.Unlock()
	}
}

// Called only after workers exit.
func (m *memory) totals() [2]int64 { return [2]int64{m.a.Load(), m.rows["total"]} }

func check(err error) {
	if err != nil {
		panic(err)
	}
}
func main() {
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if len(os.Args) > 1 && os.Args[1] == "child" {
		child := newMemory()
		child.worker()
		check(out.Encode(child.totals()))
		return
	}
	registry := map[string]*memory{"k": newMemory()}
	mem := registry["k"]
	var m manager
	m.register(mem.worker)
	m.register(mem.worker)
	guard := map[string]any{"count": len(m.jobs)}
	m.running = true
	guard["late"] = !m.register(mem.worker)
	m.clear()
	blocked := !m.register(mem.worker)
	guard["after_clear"] = []any{len(m.jobs), m.running, blocked}
	m.running = false
	m.register(mem.worker)
	guard["reopened"] = len(m.jobs)
	m.running = true
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(m.jobs[0])
	}
	wg.Wait()
	result := map[string]any{"registration": guard, "totals": mem.totals()}
	m.clear()
	delete(registry, "k")
	result["missing"] = registry["k"] == nil
	locked := mem.l.TryLock()
	result["retained"] = []any{mem.a.Load(), mem.rows["total"], locked}
	if locked {
		mem.l.Unlock()
	}

	parent := newMemory()
	exe, err := os.Executable()
	check(err)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var replies [4][2]int64
	var errs [4]error
	for i := range replies {
		wg.Go(func() {
			b, e := exec.CommandContext(ctx, exe, "child").Output()
			if e != nil {
				errs[i] = fmt.Errorf("child %d: %w", i, e)
				return
			}
			errs[i] = json.Unmarshal(b, &replies[i])
		})
	}
	wg.Wait()
	var sum [2]int64
	for i, r := range replies {
		check(errs[i])
		sum[0] += r[0]
		sum[1] += r[1]
	}
	result["children"] = replies
	result["ipc_sum"] = sum
	result["parent_after_exec"] = parent.totals()
	check(out.Encode(result))
}
