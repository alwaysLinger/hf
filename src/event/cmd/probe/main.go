// Command probe exercises the public event package and emits JSON for comparison.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/huangdijia/hyperf-go/src/event"
)

type change struct {
	trace   []string
	stopped bool
	value   string
}

func newChange() *change                     { return &change{trace: []string{}} }
func (e *change) IsPropagationStopped() bool { return e.stopped }

type action func(*change) error
type registration struct {
	fn       action
	priority int
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func record(id string) action {
	return func(e *change) error {
		e.trace = append(e.trace, id)
		return nil
	}
}

func on(d *event.Dispatcher, name string, r registration) {
	must(d.On(name, r.priority, func(_ context.Context, p any) error { return r.fn(p.(*change)) }))
}

func dispatch(stopped bool, listeners ...registration) *change {
	d := event.New()
	on(d, "other", registration{record("other"), 0})
	for _, r := range listeners {
		on(d, "change", r)
	}
	e := newChange()
	e.stopped = stopped
	must(d.Dispatch(context.Background(), "change", e))
	return e
}

func main() {
	type result struct {
		Case  string `json:"case"`
		Value any    `json:"value"`
	}
	var results []result
	add := func(name string, value any) { results = append(results, result{name, value}) }
	a, b, c := registration{record("A"), 0}, registration{record("B"), 0}, registration{record("C"), 0}
	add("event_empty", dispatch(false).trace)
	add("event_priority", dispatch(false, registration{a.fn, -1}, registration{b.fn, 10}, registration{c.fn, 10}, registration{record("D"), 0}).trace)
	add("event_equal_order", dispatch(false, a, b, c).trace)
	add("event_duplicate", dispatch(false, a, a, b).trace)
	add("event_pre_stopped", dispatch(true, a, b).trace)

	setStop := func(stop bool) registration {
		return registration{func(e *change) error {
			e.trace = append(e.trace, "set")
			e.stopped = stop
			return nil
		}, 0}
	}
	add("event_stop", dispatch(false, a, setStop(true), b).trace)
	add("event_resume", dispatch(true, setStop(false), b).trace)

	write := registration{func(e *change) error { e.value = "changed"; return nil }, 0}
	read := registration{func(e *change) error { e.trace = append(e.trace, e.value); return nil }, 0}
	changed := dispatch(false, write, read)
	add("event_mutation", []any{changed.trace, changed.value})

	failure := errors.New("failed")
	d := event.New()
	on(d, "change", a)
	on(d, "change", registration{func(e *change) error {
		e.trace = append(e.trace, "throw")
		return failure
	}, 0})
	on(d, "change", b)
	e := newChange()
	ctx := context.Background()
	err := d.Dispatch(ctx, "change", e)
	add("event_error", []any{e.trace, err == failure})

	for _, tc := range []struct {
		name    string
		initial []registration
	}{{"event_cached", []registration{a}}, {"event_cached_empty", nil}} {
		d := event.New()
		for _, r := range tc.initial {
			on(d, "change", r)
		}
		before, after := newChange(), newChange()
		must(d.Dispatch(ctx, "change", before))
		on(d, "change", registration{b.fn, 10})
		must(d.Dispatch(ctx, "change", after))
		add(tc.name, [][]string{before.trace, after.trace})
	}
	must(json.NewEncoder(os.Stdout).Encode(results))
}
