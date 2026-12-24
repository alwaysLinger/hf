package orm_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/huangdijia/hyperf-go/src/database"
	"github.com/huangdijia/hyperf-go/src/orm"
)

func trackingModel(t *testing.T) orm.Model[entry, int] {
	t.Helper()
	repo, err := entries("entries")
	if err != nil {
		t.Fatal(err)
	}
	m, err := orm.New(repo, options())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func cloneEntry(v entry) entry {
	v.Attr.Data = slices.Clone(v.Attr.Data)
	return v
}

type trackingRow struct {
	ID     int    `json:"id"`
	Parent int    `json:"parent_id"`
	Title  string `json:"title"`
	Attr   any    `json:"attr"` // SQL NULL or JSON text
}

func (row trackingRow) entry(t *testing.T) entry {
	t.Helper()
	e := entry{ID: row.ID, Parent: row.Parent, Title: row.Title}
	if err := e.Attr.Scan(row.Attr); err != nil {
		t.Fatal(err)
	}
	return e
}

func rawRow(t *testing.T, e entry) trackingRow {
	t.Helper()
	v, err := e.Attr.Value()
	if err != nil {
		t.Fatal(err)
	}
	return trackingRow{e.ID, e.Parent, e.Title, v}
}

type trackingStep struct {
	Op      string
	Row     int
	Columns []string
}

type trackingView struct {
	Original, Current trackingRow
	Dirty, Changes    map[string]any
	Flags             [][3]bool
}

var trackingInput = struct {
	Rows    []trackingRow
	Queries [][]string
	Steps   []trackingStep
}{
	Rows: []trackingRow{
		{1, 9, "原文", "[1]"},
		{1, 0, "", nil},
		{1, 9, "原文", "[2]"},
		{1, 0, "新标题", "[]"},
	},
	Queries: [][]string{{}, {"unknown"}, {"title"}, {"parent_id"}, {"attr"}, {"unknown", "attr", "title"}, {"parent_id", "parent_id"}},
	Steps: []trackingStep{
		{"track", 0, nil},
		{"replace", 1, nil},
		{"snapshot", 0, []string{"unknown", "title", "attr", "attr"}},
		{"replace", 2, nil},
		{"replace", 0, nil},
		{"discard", 0, nil},
		{"replace", 1, nil},
		{"snapshot", 0, nil},
		{"baseline", 0, nil},
		{"replace", 3, nil},
		{"snapshot", 0, []string{}},
		{"snapshot", 0, nil},
		{"discard", 0, nil},
		{"replace", 0, nil},
		{"baseline", 0, nil},
		{"snapshot", 0, nil},
	},
}

func trackSequence(t *testing.T) []trackingView {
	t.Helper()
	m := trackingModel(t)
	var state *orm.Tracked[entry]
	var out []trackingView
	for i, step := range trackingInput.Steps {
		var err error
		switch step.Op {
		case "track":
			state, err = m.Track(trackingInput.Rows[step.Row].entry(t), cloneEntry)
		case "replace":
			err = state.Replace(trackingInput.Rows[step.Row].entry(t))
		case "snapshot":
			state.SyncChanges(step.Columns...)
		case "baseline":
			state.SyncOriginal()
		case "discard":
			state.DiscardChanges()
		default:
			t.Fatalf("unknown operation %q", step.Op)
		}
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		view := trackingView{
			Original: rawRow(t, state.Original()), Current: rawRow(t, state.Current()),
			Dirty: state.Dirty(), Changes: state.Changes(),
		}
		for _, columns := range trackingInput.Queries {
			view.Flags = append(view.Flags, [3]bool{state.IsDirty(columns...), state.IsClean(columns...), state.WasChanged(columns...)})
		}
		out = append(out, view)
	}
	return out
}

func TestM19Tracking(t *testing.T) {
	out := trackSequence(t)
	no := map[string]any{}
	full := map[string]any{"parent_id": int64(0), "title": "", "attr": nil}
	subset := map[string]any{"title": "", "attr": nil}
	attr := map[string]any{"attr": "[2]"}
	pair := map[string]any{"attr": "[]", "title": "新标题"}
	back := map[string]any{"parent_id": int64(9), "title": "原文", "attr": "[1]"}
	want := []struct {
		original, current int
		dirty, changes    map[string]any
	}{
		{0, 0, no, no}, {0, 1, full, no}, {0, 1, full, subset}, {0, 2, attr, subset},
		{0, 0, no, subset}, {0, 0, no, no}, {0, 1, full, no}, {0, 1, full, full},
		{1, 1, no, full}, {1, 3, pair, full}, {1, 3, pair, no}, {1, 3, pair, pair},
		{1, 1, no, no}, {1, 0, back, no}, {0, 0, no, no}, {0, 0, no, no},
	}
	if len(out) != len(want) {
		t.Fatalf("steps=%d want=%d", len(out), len(want))
	}
	predicates := 0
	for i, w := range want {
		view := out[i]
		if view.Original != trackingInput.Rows[w.original] || view.Current != trackingInput.Rows[w.current] ||
			!reflect.DeepEqual(view.Dirty, w.dirty) || !reflect.DeepEqual(view.Changes, w.changes) {
			t.Fatalf("step %d: got %+v want %+v", i, view, w)
		}
		for j, keys := range trackingInput.Queries {
			match := func(values map[string]any) bool {
				for name := range values {
					if len(keys) == 0 || slices.Contains(keys, name) {
						return true
					}
				}
				return false
			}
			expected := [3]bool{match(w.dirty), !match(w.dirty), match(w.changes)}
			if view.Flags[j] != expected {
				t.Fatalf("step %d query %q: got %v want %v", i, keys, view.Flags[j], expected)
			}
			predicates += len(expected)
		}
	}
	t.Logf("M19 ORM tracking steps=%d queries=%d predicates=%d", len(out), len(trackingInput.Queries), predicates)
}

func TestM19TrackingPHP(t *testing.T) {
	if os.Getenv("M19_PHP") != "1" {
		t.Skip("requires isolated Hyperf runtime")
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("missing absolute Hyperf runtime path")
	}
	input, err := json.Marshal(trackingInput)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "-d", "swoole.use_shortname=Off", "testdata/tracked.php")
	cmd.Stdin = bytes.NewReader(input)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("PHP: %v: %s", err, raw)
	}
	// Decode both complete documents, preserving differences in field presence,
	// SQL NULL and array length. This fixture uses only small integers.
	decode := func(raw []byte) []map[string]any {
		t.Helper()
		var views []map[string]any
		if err := json.Unmarshal(raw, &views); err != nil {
			t.Fatalf("%v: %s", err, raw)
		}
		return views
	}
	out := trackSequence(t)
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	got, ref := decode(encoded), decode(raw)
	if len(ref) != len(out) {
		t.Fatalf("steps PHP=%d Go=%d", len(ref), len(out))
	}
	predicates := 0
	for i, view := range out {
		if !reflect.DeepEqual(got[i], ref[i]) {
			t.Fatalf("step %d %s: Go=%v PHP=%v", i, trackingInput.Steps[i].Op, got[i], ref[i])
		}
		for _, flags := range view.Flags {
			predicates += len(flags)
		}
	}
	t.Logf("M19 ORM PHP parity steps=%d queries=%d predicates=%d", len(out), len(trackingInput.Queries), predicates)
}

func TestM19TrackingIsolation(t *testing.T) {
	m := trackingModel(t)
	first := trackingInput.Rows[0].entry(t)
	if _, err := m.Track(first, nil); err == nil {
		t.Fatal("accepted missing clone")
	}
	if _, err := m.WithDeleted().Track(entry{Removed: sql.NullTime{Valid: true}}, cloneEntry); err == nil {
		t.Fatal("accepted deleted row")
	}
	state, err := m.Track(first, cloneEntry)
	if err != nil {
		t.Fatal(err)
	}
	first.Attr.Data[0] = 10
	state.Original().Attr.Data[0] = 20
	next := state.Current()
	next.Attr.Data[0] = 2
	if err := state.Replace(next); err != nil {
		t.Fatal(err)
	}
	state.SyncChanges()
	next.Attr.Data[0] = 30
	delete(state.Dirty(), "attr")
	state.Changes()["attr"] = "mutated"
	for _, bad := range []entry{{ID: 2}, {ID: 1, Removed: sql.NullTime{Valid: true}}} {
		if err := state.Replace(bad); err == nil {
			t.Fatal("accepted invalid replacement", bad)
		}
	}
	want := map[string]any{"attr": "[2]"}
	if state.Original().Attr.Data[0] != 1 || state.Current().Attr.Data[0] != 2 ||
		!maps.Equal(state.Dirty(), want) || !maps.Equal(state.Changes(), want) {
		t.Fatal("snapshot mutated", state)
	}
	unusual, err := database.NewRepository(database.Model[entry]{
		Table: "prices", Key: "id", Columns: []string{"amount"},
		Values: func(e entry) []any { return []any{decimalSnapshot{[]byte(e.Title)}} },
		Dest:   func(e *entry) []any { return []any{&e.ID, &e.Title} },
	})
	if err != nil {
		t.Fatal(err)
	}
	prices, err := orm.New(unusual, orm.Options[entry, int]{Key: entryID})
	if err != nil {
		t.Fatal(err)
	}
	price, err := prices.Track(entry{ID: 1}, cloneEntry)
	if err != nil {
		t.Fatal(err)
	}
	if err = price.Replace(entry{ID: 1, Title: "2"}); err == nil || !price.IsClean() || price.Current().Title != "" {
		t.Fatal("mutable decimal was retained", err)
	}

	// Driver byte slices must also be detached from both observable maps.
	repo, err := database.NewRepository(database.Model[entry]{
		Table: "files", Key: "id", Columns: []string{"payload"},
		Values: func(e entry) []any { return []any{[]byte(e.Title)} },
		Dest:   func(e *entry) []any { return []any{&e.ID, &e.Title} },
	})
	if err != nil {
		t.Fatal(err)
	}
	files, err := orm.New(repo, orm.Options[entry, int]{Key: entryID})
	if err != nil {
		t.Fatal(err)
	}
	file, err := files.Track(entry{ID: 1}, cloneEntry)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Replace(entry{ID: 1, Title: "x"}); err != nil {
		t.Fatal(err)
	}
	file.SyncChanges()
	file.Dirty()["payload"].([]byte)[0] = 'a'
	file.Changes()["payload"].([]byte)[0] = 'b'
	if string(file.Dirty()["payload"].([]byte)) != "x" || string(file.Changes()["payload"].([]byte)) != "x" {
		t.Fatal("shared driver bytes")
	}
}

type decimalSnapshot struct{ digits []byte }

func (d decimalSnapshot) Decompose([]byte) (byte, bool, []byte, int32) {
	return 0, false, d.digits, 0
}
