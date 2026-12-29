package hftest

import (
	"reflect"
	"testing"

	"github.com/hyperf/hf/database"
)

// AssertCount checks all rows matching q, regardless of ordering and paging.
// Include tenant and soft-delete filters explicitly. Query failures fail the
// test without printing driver errors, SQL or parameters.
func AssertCount[T any](t testing.TB, db database.Executor, repo database.Repository[T], q database.Query, want int64) {
	t.Helper()
	if v := reflect.ValueOf(db); db == nil || v.Kind() == reflect.Pointer && v.IsNil() {
		t.Fatal("hftest: missing database executor")
	}
	got, err := repo.Count(t.Context(), db, q)
	if err != nil {
		t.Fatal("hftest: count query failed")
	}
	if got != want {
		t.Fatalf("hftest: row count %d, want %d", got, want)
	}
}
