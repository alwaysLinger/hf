package config_test

import (
	"reflect"
	"sync"
	"testing"

	"github.com/huangdijia/hyperf-go/src/config"
)

func check(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestPaths(t *testing.T) {
	r := config.New(map[string]any{
		"a.b": 10, "c.d": nil, "": "empty",
		"a": map[string]any{"b": 0, "null": nil, "flag": false, "x.y": 1},
	})
	for _, tc := range []struct {
		key  string
		want any
		has  bool
	}{
		{"a.b", 0, true}, {"c.d", "miss", true}, {"", "empty", true},
		{"a.null", nil, true}, {"a.flag", false, true}, {"a.null.b", "miss", false},
		{"a.x.y", "miss", false}, {"absent", "miss", false},
	} {
		t.Run(tc.key, func(t *testing.T) {
			check(t, r.Get(tc.key, "miss"), tc.want)
			check(t, r.Has(tc.key), tc.has)
		})
	}
	r.Set("c.d", 42)
	check(t, r.Get("c", nil), map[string]any{"d": 42})
	r.Set("a.null..field", "value")
	r.Set("a.b.child", nil)
	check(t, r.Get("a.null..field", nil), "value")
	check(t, r.Has("a.b.child"), true)
	check(t, r.Get("a.flag", nil), false)
}

func TestFallbackCanWrite(t *testing.T) {
	var r config.Repository
	calls := 0
	lazy := func() any {
		calls++
		r.Set("once", nil)
		return "computed"
	}
	check(t, r.Get("once", lazy), "computed")
	check(t, r.Get("once", lazy), nil)
	check(t, calls, 1)
}

func TestNumericKeys(t *testing.T) {
	r := config.New(nil)
	r.Set("list.0", 1)
	r.Set("list.1", 2)
	check(t, r.Get("list", nil), []any{1, 2})
	for _, part := range []string{"01", "+1", "-1", "2", "18446744073709551616"} {
		check(t, r.Has("list."+part), false)
		check(t, r.Get("list."+part, -1), -1)
	}
	r.Set("list.4", 4)
	check(t, r.Has("list.2"), false)
	check(t, r.Get("list.4", nil), 4)
	check(t, r.Get("list.1", nil), 2)
}

func TestProjection(t *testing.T) {
	r := config.New(map[string]any{
		"groups":  []any{map[string]any{"names": []any{"A", "B"}}, nil, map[string]any{"names": []any{"C"}}},
		"ordered": map[string]any{"z": 2, "a": 1},
	})
	check(t, r.Has("groups.*.names"), false)
	check(t, r.Get("groups.*.names.0", "miss"), []any{"A", nil, "C"})
	check(t, r.Get("groups.*.names.*", nil), []any{"A", "B", "C"})
	check(t, r.Get("groups.1.*", "miss"), "miss")
	check(t, r.Get("ordered.*", nil), []any{1, 2})
	r.Set("ordered.*", 9)
	check(t, r.Get("ordered.*", nil), []any{9, 9})
	r.Set("groups.*.names.*", "new")
	check(t, r.Get("groups.*.names", nil), []any{[]any{"new", "new"}, []any{}, []any{"new"}})
}

func TestSnapshots(t *testing.T) {
	item := map[string]any{"name": "first"}
	items := []any{item, nil}
	r := config.New(map[string]any{"items": items})
	item["name"] = "second"
	check(t, r.Get("items.0.name", nil), "first")
	r.Set("items.*", item)
	item["name"] = "third"
	r.Set("items.0.name", "changed")
	out := r.Get("items", nil).([]any)
	out[0] = nil
	out[1].(map[string]any)["name"] = "external"
	check(t, r.Get("items.*.name", nil), []any{"changed", "second"})
}

func TestConcurrentWildcardSnapshot(t *testing.T) {
	r := config.New(map[string]any{"values": []any{0, 0}})
	var wg sync.WaitGroup
	for id := range 8 {
		wg.Go(func() {
			for range 100 {
				r.Set("values.*", id)
				if !r.Has("values.1") {
					t.Error("lost second item")
					return
				}
				pair := r.Get("values", nil).([]any)
				if pair[0] != pair[1] {
					t.Errorf("partial update %v", pair)
					return
				}
				pair[1] = nil
			}
		})
	}
	wg.Wait()
}
