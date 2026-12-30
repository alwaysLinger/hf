package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type chunkProbe struct {
	Executor
	query string
	args  []any
	err   error
}

func (p *chunkProbe) QueryContext(_ context.Context, query string, args ...any) (*sql.Rows, error) {
	p.query, p.args = query, args
	return nil, p.err
}

func TestChunkByID(t *testing.T) {
	ctx := t.Context()
	visit := func([]item) (bool, error) { t.Fatal("unexpected callback"); return false, nil }
	for _, d := range []Dialect{MySQL, PostgreSQL, SQLite, SQLServer} {
		r := repo(t, d, "items")
		q := Query{}.WhereIn("label", "a", "b")
		fail := errors.New("read failed")
		p := &chunkProbe{err: fail}
		if err := r.ChunkByID(ctx, p, q, 1000, visit); !errors.Is(err, fail) || !strings.Contains(p.query, " ORDER BY "+d.quote("id")+" ASC") || !reflect.DeepEqual(p.args, []any{"a", "b", 1001}) {
			t.Fatal(d, p, err)
		}
		sql, args, err := r.cursorSQL(q, &Cursor{Key: int64(45)}, false, 2)
		if err != nil || !strings.Contains(sql, " AND "+d.quote("id")+" > "+d.param(3)) || !reflect.DeepEqual(args, []any{"a", "b", int64(45), 3}) {
			t.Fatal(d, sql, args, err)
		}
		for _, bad := range []Query{q.Page(2, 0), q.OrderBy("id", false), q.Join(r.Source(), "id", "id"), q.WhereInQuery("id", r.Source(), "id", Query{}), q.Where("unknown", "=", 1)} {
			if err := r.ChunkByID(ctx, nil, bad, 1, visit); err == nil {
				t.Error("accepted invalid query", bad)
			}
		}
		for _, n := range []int{-1, 0, 1001} {
			if err := r.ChunkByID(ctx, nil, q, n, visit); err == nil {
				t.Error("accepted invalid size", n)
			}
		}
		if err := r.ChunkByID(ctx, nil, q, 1, nil); err == nil {
			t.Error("nil visitor")
		}
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if err := r.ChunkByID(canceled, nil, q, 1, visit); !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}
}

func TestChunkByIDBoundary(t *testing.T) {
	type row struct {
		id        sql.NullInt64
		tag, name string
	}
	r, err := NewRepository(Model[row]{
		Table: "items", Key: "id", Columns: []string{"tag", "name"},
		Values: func(v row) []any { return []any{v.tag, v.name} },
		Dest:   func(v *row) []any { return []any{&v.id, &v.tag, &v.name} },
	})
	if err != nil {
		t.Fatal(err)
	}
	// This driver ignores the boundary. Reject an unusable or stationary key
	// before the callback sees the same batch again.
	for _, key := range []driver.Value{nil, int64(0)} {
		probe := &historyProbe{rows: [][]driver.Value{{key, "a", "one"}, {int64(7), "a", "two"}}}
		db := sql.OpenDB(probe)
		calls := 0
		err := r.ChunkByID(t.Context(), db, Query{}.Where("tag", "=", "a"), 1, func([]row) (bool, error) {
			calls++
			return calls < 2, nil
		})
		db.Close()
		want := 0
		if key != nil {
			want = 1
		}
		if err == nil || calls != want || len(probe.queries) != want+1 {
			t.Fatal(key, err, calls, probe.queries)
		}
	}
}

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
