package event_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hyperf/hf/event"
)

func named(t *testing.T, table map[string][]string) *event.NamedDispatcher {
	t.Helper()
	d, err := event.NewNamed(table)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func registerName(t *testing.T, d *event.NamedDispatcher, name string, priority int, fn event.Listener) {
	t.Helper()
	if err := d.On(name, priority, fn); err != nil {
		t.Fatal(err)
	}
}

func TestNamedMatches(t *testing.T) {
	table := map[string][]string{"paid": {"order", "audit", "paid", "audit"}, "draft": {"order"}, "order": {"root"}}
	d := named(t, table)
	table["paid"][1] = "other"
	delete(table, "draft")
	record := func(label string) event.Listener {
		return func(_ context.Context, p any) error {
			p.(*message).value += label
			return nil
		}
	}
	a := record("A")
	registerName(t, d, "audit", 1, a)
	registerName(t, d, "paid", 1, record("P"))
	registerName(t, d, "order", 1, record("O"))
	registerName(t, d, "audit", 1, a)
	registerName(t, d, "order", 10, record("H"))
	registerName(t, d, "root", 0, record("R"))
	registerName(t, d, "other", 0, record("X"))
	for name, want := range map[string]string{"paid": "HAPOA", "draft": "HO", "order": "HOR", "other": "X", "unknown": ""} {
		m := new(message)
		if err := d.Dispatch(t.Context(), name, m); err != nil || m.value != want {
			t.Fatalf("%s: got %q %v, want %q", name, m.value, err, want)
		}
	}
}

func TestNamedIndependentSnapshots(t *testing.T) {
	d := named(t, map[string][]string{"paid": {"order"}, "draft": {"order"}})
	ctx := t.Context()
	for _, name := range []string{"paid", "order"} {
		if err := d.Dispatch(ctx, name, nil); err != nil {
			t.Fatal(err)
		}
	}
	failure := errors.New("expected")
	registerName(t, d, "order", 0, func(context.Context, any) error { return failure })
	if err := d.Dispatch(ctx, "paid", nil); err != nil {
		t.Fatal(err)
	}
	if err := d.Dispatch(ctx, "draft", nil); err != failure {
		t.Fatalf("got %v, want original error", err)
	}
}

func TestNamedBinding(t *testing.T) {
	ctx := t.Context()
	d := named(t, map[string][]string{"paid": {"order"}, "draft": {"order"}})
	if err := d.Dispatch(ctx, "paid", nil); err != nil {
		t.Fatal(err)
	}
	finish, err := d.BeginBinding()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.BeginBinding(); err == nil {
		t.Fatal("overlapping bindings accepted")
	}
	unexpected := func(context.Context, any) error { return errors.New("partial registration") }
	for _, name := range []string{"paid", "order"} {
		err := d.On(name, 0, unexpected)
		if err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "paid") {
			t.Fatalf("missing registration or frozen target %q: %v", name, err)
		}
	}
	if err := d.Dispatch(ctx, "draft", nil); err == nil {
		t.Fatal("dispatch succeeded during binding")
	}
	calls := 0
	registerName(t, d, "draft", 0, func(context.Context, any) error { calls++; return nil })
	finish()

	// A deferred cleanup from the first assembly cannot unlock another one.
	next, err := d.BeginBinding()
	if err != nil {
		t.Fatal(err)
	}
	finish()
	if err := d.Dispatch(ctx, "draft", nil); err == nil {
		t.Fatal("previous finish released a different binding")
	}
	next()
	for _, name := range []string{"paid", "draft", "order"} {
		if err := d.Dispatch(ctx, name, nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if calls != 1 {
		t.Fatalf("draft listener ran %d times", calls)
	}
	// Late registration outside binding keeps the standalone cache contract.
	registerName(t, d, "order", 0, unexpected)
	if err := d.Dispatch(ctx, "draft", nil); err != nil || calls != 2 {
		t.Fatal(err, calls)
	}
}

func TestNamedStopAndReentrantRegistration(t *testing.T) {
	d := named(t, map[string][]string{"paid": {"order"}})
	registerName(t, d, "order", 1, func(_ context.Context, p any) error {
		p.(*message).stopped = true
		return d.On("order", 1, func(context.Context, any) error { return errors.New("late callback") })
	})
	registerName(t, d, "paid", 0, func(context.Context, any) error { return errors.New("propagation continued") })
	m := new(message)
	if err := d.Dispatch(t.Context(), "paid", m); err != nil || m.checks != 1 {
		t.Fatalf("checks=%d, err=%v", m.checks, err)
	}
}

func TestNamedValidation(t *testing.T) {
	for _, table := range []map[string][]string{{"": nil}, {"paid": {""}}} {
		if _, err := event.NewNamed(table); err == nil {
			t.Fatal("empty name accepted")
		}
	}
	d := named(t, map[string][]string{"paid": {"order"}})
	if d.On("order", 0, nil) == nil || d.On("", 0, func(context.Context, any) error { return nil }) == nil || d.Dispatch(t.Context(), "", nil) == nil {
		t.Fatal("invalid input accepted")
	}
}

func TestNamedConcurrentRegistrationOrder(t *testing.T) {
	d := named(t, map[string][]string{"paid": {"order", "audit"}, "draft": {"order", "audit"}})
	var wg sync.WaitGroup
	var hits atomic.Int64
	for i := range 64 {
		wg.Go(func() {
			label := string(rune('A' + i))
			if err := d.On([]string{"order", "audit"}[i%2], 0, func(_ context.Context, p any) error {
				hits.Add(1)
				p.(*message).value += label
				return nil
			}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	var a, b message
	ctx := t.Context()
	for name, p := range map[string]*message{"paid": &a, "draft": &b} {
		wg.Go(func() {
			if err := d.Dispatch(ctx, name, p); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if hits.Load() != 128 || a.value != b.value {
		t.Fatalf("inconsistent queues: %q %q", a.value, b.value)
	}
}
