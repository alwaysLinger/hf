package orm_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/hyperf/hf/database/transaction"
)

func TestM22PartialPHP(t *testing.T) {
	if os.Getenv("M22_PHP") != "1" {
		t.Skip("requires isolated PHP and MySQL")
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("missing absolute Hyperf runtime path")
	}
	input := trackingInput
	input.Rows = []trackingRow{{1, 9, "old", nil}, {1, 0, "new", nil}}
	input.Steps = []trackingStep{
		{"track", 0, nil},
		{"replace", 1, nil},
		{"snapshot", 0, []string{"title"}},
		{"partial", 0, []string{"title"}},
	}
	ctx := t.Context()
	db, model := fixture(t, options())
	before := input.Rows[0].entry(t)
	if out := transaction.Within(ctx, db, func(tx *transaction.Scope) error { return model.Create(ctx, tx, before) }); out.Err != nil {
		t.Fatal(out)
	}
	edit, err := model.Track(before, cloneEntry)
	if err != nil {
		t.Fatal(err)
	}
	if err := edit.Replace(input.Rows[1].entry(t)); err != nil {
		t.Fatal(err)
	}
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		return edit.SaveExcept(ctx, tx, func(dst *entry, src entry) { dst.Parent = src.Parent })
	})
	row, err := model.Find(ctx, db, 1)
	if out.State != transaction.Committed || out.Err != nil || err != nil || row.Parent != 9 || row.Title != "new" {
		t.Fatal(out, row, err)
	}
	view := trackingView{
		Original: rawRow(t, edit.Original()), Current: rawRow(t, edit.Current()),
		Dirty: edit.Dirty(), Changes: edit.Changes(),
	}
	for _, keys := range input.Queries {
		view.Flags = append(view.Flags, [3]bool{edit.IsDirty(keys...), edit.IsClean(keys...), edit.WasChanged(keys...)})
	}
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, filepath.Join(home, "bin", "php"), "-d", "swoole.use_shortname=Off", "testdata/tracked.php")
	cmd.Stdin = bytes.NewReader(payload)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("PHP: %v: %s", err, raw)
	}
	var ref []map[string]any
	if err := json.Unmarshal(raw, &ref); err != nil || len(ref) != len(input.Steps) {
		t.Fatalf("PHP: %v: %s", err, raw)
	}
	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if want := ref[len(ref)-1]; !reflect.DeepEqual(got, want) {
		t.Fatalf("partial sync Go=%v PHP=%v", got, want)
	}
	t.Logf("M22 PHP: partial title sync, parent_id=0 pending, %d predicates", 3*len(input.Queries))
}
