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

func TestUpdateColumnsWhere(t *testing.T) {
	type row struct{}
	m := Model[row]{Table: "items", Key: "id", Columns: []string{"tenant", "enabled", "deleted_at", "version"},
		Values: func(row) []any { return nil }, Dest: func(*row) []any { return nil }}
	ctx := t.Context()
	changes := map[string]any{"version": 9, "enabled": false}
	for _, tc := range []struct {
		dialect Dialect
		want    string
	}{
		{MySQL, "UPDATE `items` SET `enabled` = ?, `version` = ? WHERE `id` = ? AND `tenant` IN (?, ?) AND `deleted_at` IS NULL AND `version` = ?"},
		{SQLite, `UPDATE "items" SET "enabled" = ?, "version" = ? WHERE "id" = ? AND "tenant" IN (?, ?) AND "deleted_at" IS NULL AND "version" = ?`},
		{PostgreSQL, `UPDATE "items" SET "enabled" = $1, "version" = $2 WHERE "id" = $3 AND "tenant" IN ($4, $5) AND "deleted_at" IS NULL AND "version" = $6`},
		{SQLServer, "UPDATE [items] SET [enabled] = @p1, [version] = @p2 WHERE [id] = @p3 AND [tenant] IN (@p4, @p5) AND [deleted_at] IS NULL AND [version] = @p6"},
	} {
		t.Run(string(tc.dialect), func(t *testing.T) {
			r, err := NewRepositoryFor(tc.dialect, m)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			version := valueFunc(func() (driver.Value, error) { calls++; return int64(8), nil })
			where := Query{}.WhereIn("items.tenant", 7, 12).Where("deleted_at", "=", sql.NullTime{}).Where("version", "=", version)
			db := new(patchRecorder)
			n, err := r.UpdateColumnsWhere(ctx, db, 42, where, changes)
			if err != nil || n != 1 || calls != 1 || db.statement != tc.want || !reflect.DeepEqual(db.args, []any{false, int64(9), 42, 7, 12, int64(8)}) {
				t.Fatal(db, n, calls, err)
			}
		})
	}
	r, err := NewRepository(m)
	if err != nil {
		t.Fatal(err)
	}
	guard := Query{}.Where("tenant", "=", 7)
	for _, bad := range []Query{
		{}, guard.OrderBy("id", false), guard.Page(2, 0), guard.Join(r.Source(), "id", "tenant"),
		guard.WhereInQuery("tenant", r.Source(), "id", Query{}), guard.Where("bad", "=", 1),
		guard.Where("tenant", "OR", 1), guard.Where("version", "<", nil),
	} {
		if _, err := r.UpdateColumnsWhere(ctx, nil, 42, bad, changes); err == nil {
			t.Fatal("invalid guard", bad)
		}
	}
	for _, bad := range []map[string]any{nil, {"id": 1}, {"enabled": true, "other": nil}} {
		if _, err := r.UpdateColumnsWhere(ctx, nil, 42, guard, bad); err == nil {
			t.Fatal("invalid patch", bad)
		}
	}
	if _, err := r.UpdateColumnsWhere(ctx, nil, nil, guard, changes); err == nil {
		t.Fatal("missing key")
	}
	db := new(patchRecorder)
	if _, err := r.UpdateColumnsWhere(ctx, db, 42, Query{}.WhereIn("tenant"), changes); err != nil || db.statement != "UPDATE `items` SET `enabled` = ?, `version` = ? WHERE `id` = ? AND 1 = 0" {
		t.Fatal(db, err)
	}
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
