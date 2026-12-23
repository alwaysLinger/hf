package provider_test

import (
	"reflect"
	"sync"
	"testing"

	"github.com/huangdijia/hyperf-go/src/provider"
)

type config = map[string]any

func check(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestProviderOrderAndSnapshots(t *testing.T) {
	row := config{"id": "L"}
	src := config{"listeners": []any{row}, "dependencies": config{"logger": "first"}}
	calls := 0
	first := func() config { calls++; return src }
	last := func() config { return config{"dependencies": config{"logger": "last"}} }
	out, err := provider.LoadProviders(nil, first, first, last)
	if err != nil {
		t.Fatal(err)
	}
	check(t, calls, 2)
	check(t, out["dependencies"], config{"logger": "last"})
	list := out["listeners"].([]any)
	check(t, len(list), 2)
	list[0].(config)["id"] = "mutated"
	check(t, list[1], config{"id": "L"})
	check(t, row, config{"id": "L"})
	check(t, src["dependencies"], config{"logger": "first"})
}

func TestRecursive(t *testing.T) {
	got, err := provider.Merge(
		config{"a": config{"path": "x", "dependencies": config{"key": "a"}}, "b": nil, "c": []any{}, "d": config{}, "e": 1},
		config{"a": config{"path": []any{"y", "z"}, "dependencies": config{"key": "b"}}, "b": false, "c": config{"x": 1}, "d": []any{1}, "e": config{}},
		config{"b": 0, "c": []any{}, "d": 2, "e": []any{}},
	)
	if err != nil {
		t.Fatal(err)
	}
	check(t, got, config{
		"a": config{"path": []any{"x", "y", "z"}, "dependencies": config{"key": []any{"a", "b"}}},
		"b": []any{nil, false, 0}, "c": config{"x": 1}, "d": []any{1, 2}, "e": []any{1},
	})
}

func TestPrioritySelection(t *testing.T) {
	p := provider.NewPriorityDefinition
	original := p("A", -7).Merge(p("B", -4))
	check(t, original.GetDefinition(), "B")
	raised := original.Merge(p("A", -4)).Merge(p("B", -8))
	check(t, raised.GetDefinition(), "B")
	snapshot := raised.GetDependencies()
	snapshot["A"] = 13
	check(t, raised.GetDependencies(), map[string]int{"A": -4, "B": -4})
	check(t, original.GetDependencies(), map[string]int{"A": -7, "B": -4})
	with := func(def any) config { return config{"dependencies": config{"store": def}} }
	got, err := provider.Merge(with("plain"), with(original), with(p("C", -1)), with("ignored"))
	if err != nil {
		t.Fatal(err)
	}
	winner := got["dependencies"].(config)["store"].(provider.PriorityDefinition)
	check(t, winner.GetDefinition(), "C")
	check(t, winner.GetDependencies(), map[string]int{"A": -7, "B": -4, "C": -1})
}

func TestRejectUnsupportedInputs(t *testing.T) {
	cyclic := config{}
	cyclic["loop"] = cyclic
	for name, inputs := range map[string][]config{
		"cycle":                {cyclic},
		"integer key":          {{"0": "a"}},
		"unsupported leaf":     {{"x": []any{make(chan int)}}},
		"mixed array":          {{"k": config{"x": 1}}, {"k": 1}},
		"reverse mixed array":  {{"k": 1}, {"k": config{"x": 1}}},
		"dependencies scalar":  {{"dependencies": false}},
		"dependencies numeric": {{"dependencies": config{"42": "A"}}},
		"dependencies invalid": {{"dependencies": config{"k": nil}}},
		"empty priority":       {{"dependencies": config{"k": provider.PriorityDefinition{}}}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := provider.Merge(inputs...)
			if err == nil || got != nil {
				t.Fatalf("got %#v, %v", got, err)
			}
		})
	}
}

func TestConcurrentIndependentMerges(t *testing.T) {
	p := provider.NewPriorityDefinition
	base := config{"dependencies": config{"k": p("A", 1)}}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			out, err := provider.Merge(base, config{"dependencies": config{"k": p("B", i)}})
			if err != nil {
				t.Error(err)
				return
			}
			got := out["dependencies"].(config)["k"].(provider.PriorityDefinition).GetDependencies()
			if got["B"] != i {
				t.Errorf("wrong candidate %v", got)
			}
		})
	}
	wg.Wait()
	check(t, base["dependencies"].(config)["k"].(provider.PriorityDefinition).GetDependencies(), map[string]int{"A": 1})
}
