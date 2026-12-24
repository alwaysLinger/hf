package collection_test

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/huangdijia/hyperf-go/src/collection"
)

type row struct {
	Kind string
	N    int
}

type sample struct {
	Items []row
	Size  int
}

type projections struct {
	Mapped   []int
	Filtered []row
	Grouped  []collection.Group[string, row]
	Keyed    map[string]row
	Chunks   [][]row
}

func project(c sample) projections {
	kind := func(r row) string { return r.Kind }
	return projections{
		Mapped:   collection.Map(c.Items, func(r row) int { return r.N * 2 }),
		Filtered: collection.Filter(c.Items, func(r row) bool { return r.N > 0 }),
		Grouped:  collection.GroupBy(c.Items, kind),
		Keyed:    collection.KeyBy(c.Items, kind),
		Chunks:   collection.Chunk(c.Items, c.Size),
	}
}

func TestM19Collection(t *testing.T) {
	a, b, c, d := row{"z", 0}, row{"a", 3}, row{"z", 2}, row{"b", -1}
	rows := []row{a, b, c, d}
	got := project(sample{rows, 3})
	want := projections{
		Mapped:   []int{0, 6, 4, -2},
		Filtered: []row{b, c},
		Grouped:  []collection.Group[string, row]{{Key: "z", Items: []row{a, c}}, {Key: "a", Items: []row{b}}, {Key: "b", Items: []row{d}}},
		Keyed:    map[string]row{"z": c, "a": b, "b": d},
		Chunks:   [][]row{{a, b, c}, {d}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	got.Chunks[0][0].N = 17
	got.Grouped[0].Items[1].N = 18
	got.Filtered[0].N = 19
	if !slices.Equal(rows, []row{a, b, c, d}) {
		t.Fatalf("modified input: %+v", rows)
	}
	if empty := project(sample{}); !reflect.DeepEqual(empty, projections{[]int{}, []row{}, []collection.Group[string, row]{}, map[string]row{}, [][]row{}}) {
		t.Errorf("nil result: %#v", empty)
	}
	for _, size := range []int{-1, 0} {
		if chunks := collection.Chunk(rows, size); chunks == nil || len(chunks) != 0 {
			t.Errorf("unexpected chunks for %d: %v", size, chunks)
		}
	}
	if !reflect.DeepEqual(collection.Chunk(rows, math.MaxInt), [][]row{rows}) {
		t.Fatal("maximum size should yield one chunk")
	}
	if keyed := collection.KeyBy(rows, func(r row) bool { return r.N > 0 }); keyed[true] != c || keyed[false] != d {
		t.Error(keyed)
	}
}

func TestM19HyperfCollection(t *testing.T) {
	if os.Getenv("M19_PHP") != "1" {
		t.Skip("requires isolated Hyperf runtime")
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("HYPERF_PHP_HOME must be absolute")
	}
	rows := []row{{"z", 0}, {"a", 3}, {"z", 2}, {"b", -1}}
	cases := []sample{
		{[]row{}, 3},
		{rows[:1], 2},
		{rows, 0},
		{rows, -1},
		{rows, 1},
		{rows, 2},
		{rows, 3},
		{[]row{{"上海", 2}, {"", 0}, {"上海", 4}, {"北京", 6}}, 7},
	}
	raw, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "testdata/reference.php")
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Hyperf: %v %s", err, out)
	}
	var results []projections
	if err = json.Unmarshal(out, &results); err != nil || len(results) != len(cases) {
		t.Fatalf("invalid reference output: %v %s", err, out)
	}
	for i, c := range cases {
		if got := project(c); !reflect.DeepEqual(got, results[i]) {
			t.Errorf("case %d: Go %+v PHP %+v", i+1, got, results[i])
		}
	}
	if !t.Failed() {
		t.Logf("collection parity: %d inputs, %d matched projections", len(cases), len(cases)*5)
	}
}
