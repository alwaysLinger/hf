package database

import (
	"reflect"
	"strings"
	"testing"
)

func TestCursorSQL(t *testing.T) {
	for _, d := range []Dialect{MySQL, PostgreSQL, SQLite, SQLServer} {
		r := repo(t, d, "items")
		q := Query{}.Where("id", ">", 0).OrderBy("label", true)
		b := &Cursor{Value: "a' OR 1=1", Key: 9}
		sql, args, err := r.cursorSQL(q, b, true, 3)
		if err != nil || strings.Contains(sql, "OR 1=1") || !strings.Contains(sql, d.quote("label")+" > "+d.param(2)) ||
			!strings.Contains(sql, d.quote("id")+" < "+d.param(4)) || !strings.Contains(sql, d.param(5)) ||
			!reflect.DeepEqual(args, []any{0, b.Value, b.Value, 9, 4}) {
			t.Fatal(d, sql, args, err)
		}
		if len(q.filters) != 1 {
			t.Fatal("mutated original query")
		}
		for _, bad := range []Query{q.Page(2, 0), q.Join(r.Source(), "id", "id"), q.OrderBy("bad", true)} {
			if _, _, err := r.CursorPage(t.Context(), nil, bad, nil, false, 2); err == nil {
				t.Fatal("invalid query accepted")
			}
		}
		for _, boundary := range []*Cursor{{Key: 1}, {Value: "x"}, {Value: (*int)(nil), Key: 2}} {
			if _, _, err := r.cursorSQL(q, boundary, false, 1); err == nil {
				t.Fatal("missing cursor field")
			}
		}
		for _, n := range []int{0, 1001} {
			if _, _, err := r.cursorSQL(q, nil, false, n); err == nil {
				t.Fatal("invalid limit")
			}
		}
	}
}
