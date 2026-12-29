package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"reflect"
	"testing"
	"time"
)

type patchRecorder struct {
	Executor
	statement string
	args      []any
}

func (p *patchRecorder) ExecContext(_ context.Context, q string, args ...any) (sql.Result, error) {
	p.statement, p.args = q, args
	return driver.RowsAffected(1), nil
}

func TestUpdateColumns(t *testing.T) {
	ctx := t.Context()
	type row struct{ Label, Other, Count any }
	mapping := Model[row]{
		Table: "order", Key: "id", Columns: []string{"title", "other", "count"},
		Values: func(v row) []any { return []any{v.Label, v.Other, v.Count} },
		Dest:   func(*row) []any { return nil },
	}
	for _, tc := range []struct {
		dialect Dialect
		want    string
	}{
		{MySQL, "UPDATE `order` SET `title` = ?, `count` = ? WHERE `id` = ?"},
		{SQLite, `UPDATE "order" SET "title" = ?, "count" = ? WHERE "id" = ?`},
		{PostgreSQL, `UPDATE "order" SET "title" = $1, "count" = $2 WHERE "id" = $3`},
		{SQLServer, "UPDATE [order] SET [title] = @p1, [count] = @p2 WHERE [id] = @p3"},
	} {
		t.Run(string(tc.dialect), func(t *testing.T) {
			repo, err := NewRepositoryFor(tc.dialect, mapping)
			if err != nil {
				t.Fatal(err)
			}
			const title = "O'Neill ? 中文"
			calls := 0
			label := valueFunc(func() (driver.Value, error) { calls++; return title, nil })
			now := time.Now()
			changes, err := repo.Diff(row{"old", now, 3}, row{label, now.UTC(), 0})
			if err != nil || !reflect.DeepEqual(changes, map[string]any{"title": title, "count": int64(0)}) {
				t.Fatal(changes, err)
			}
			db := new(patchRecorder)
			n, err := repo.UpdateColumns(ctx, db, 9, changes)
			if err != nil || n != 1 || calls != 1 || db.statement != tc.want || !reflect.DeepEqual(db.args, []any{title, int64(0), 9}) {
				t.Fatal(db, n, calls, err)
			}
		})
	}
	r, err := NewRepository(mapping)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []map[string]any{nil, {}, {"id": 1}, {"Title": 1}, {"title": 1, "bad": 1}, {"title,count": 2}, {"order.title": 3}, {"count": struct{}{}}} {
		if _, err := r.UpdateColumns(ctx, nil, 1, bad); err == nil {
			t.Fatal("invalid column or value", bad)
		}
	}
	if _, err := r.UpdateColumns(ctx, nil, nil, map[string]any{"count": 0}); err == nil {
		t.Fatal("missing key")
	}
	bytes := []byte("ab")
	changes, err := r.Diff(row{nil, []byte(nil), sql.NullString{}}, row{bytes, []byte{}, nil})
	bytes[0] = 'x'
	if err != nil || !reflect.DeepEqual(changes, map[string]any{"title": []byte("ab"), "other": []byte{}}) {
		t.Fatal(changes, err)
	}
	failed := errors.New("conversion failed")
	v := valueFunc(func() (driver.Value, error) { return nil, failed })
	if changed, err := r.Diff(row{}, row{1, v, 2}); !errors.Is(err, failed) || changed != nil {
		t.Fatal(changed, err)
	}
	if _, err = r.Diff(row{v, nil, nil}, row{}); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	r.model.Values = func(row) []any { return nil }
	if _, err = r.Diff(row{}, row{}); err == nil {
		t.Fatal("invalid mapping")
	}
}
