package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/interop/orderstore"
)

func repo(t *testing.T, d Dialect, table string) Repository[item] {
	t.Helper()
	r, err := NewRepositoryFor(d, mapping(table))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestDialectSQL(t *testing.T) {
	for _, tc := range []struct {
		dialect                   Dialect
		left, right, prefix, tail string
	}{
		{MySQL, "`", "`", "", " LIMIT ? OFFSET ?"},
		{SQLite, "\"", "\"", "", " LIMIT ? OFFSET ?"},
		{PostgreSQL, "\"", "\"", "$", " LIMIT $5 OFFSET $6"},
		{SQLServer, "[", "]", "@p", " OFFSET @p5 ROWS FETCH NEXT @p6 ROWS ONLY"},
	} {
		t.Run(string(tc.dialect), func(t *testing.T) {
			a, b := repo(t, tc.dialect, "order"), repo(t, tc.dialect, "names")
			if a.Dialect() != tc.dialect || a.Source().HasColumn("foo") || !a.Source().HasColumn("id") {
				t.Fatal("source mismatch")
			}
			expand := func(s string) string {
				for i := 1; i <= 4; i++ {
					var slot string
					if tc.prefix == "" {
						slot = "?"
					} else {
						slot = fmt.Sprint(tc.prefix, i)
					}
					s = strings.ReplaceAll(s, fmt.Sprint("#", i), slot)
				}
				return strings.NewReplacer("[", tc.left, "]", tc.right).Replace(s)
			}
			if a.insert != expand("INSERT INTO [order] ([id], [label]) VALUES (#1, #2)") ||
				a.update != expand("UPDATE [order] SET [label] = #1 WHERE [id] = #2") ||
				a.remove != expand("DELETE FROM [order] WHERE [id] = #1") ||
				a.selectSQL+a.byKey != expand("SELECT [id], [label] FROM [order] WHERE [id] = #1") {
				t.Fatalf("CRUD: %+v", a)
			}
			input := "O'Neil ? 中文"
			sub := Query{}.WhereIn("id", 2, 3)
			q := Query{}.Join(b.Source(), "label", "label").Where("id", ">", 0).WhereInQuery("id", b.Source(), "id", sub).Where("names.label", "=", input).OrderBy("names.label", true).Page(5, 2)
			stmt, args, err := a.SelectSQL(q)
			want := expand("SELECT [order].[id], [order].[label] FROM [order] INNER JOIN [names] ON [order].[label] = [names].[label] WHERE [order].[id] > #1 AND [order].[id] IN (SELECT [id] FROM [names] WHERE [id] IN (#2, #3)) AND [names].[label] = #4 ORDER BY [names].[label] DESC, [order].[id], [names].[id]") + tc.tail
			values := []any{0, 2, 3, input, 5, 2}
			if tc.dialect == SQLServer {
				values[4], values[5] = 2, 5
			}
			if err != nil || stmt != want || !slices.Equal(args, values) {
				t.Fatalf("got %s %v %v, want %s %v", stmt, args, err, want, values)
			}
			// Adding joins on two independent branches must not mutate shared slices.
			branch := q.LeftJoin(repo(t, tc.dialect, "tags").Source(), "names.id", "id").OrderBy("order.id", false)
			if sql, _, err := a.SelectSQL(branch); err != nil || !strings.Contains(sql, expand(" LEFT JOIN [tags] ON [names].[id] = [tags].[id]")) {
				t.Fatal(sql, err)
			}
			if sql, _, err := a.SelectSQL(q); err != nil || sql != want {
				t.Fatal("branch mutated", sql, err)
			}
		})
	}
}

func TestInvalidDialectQuery(t *testing.T) {
	if _, err := NewRepositoryFor("unknown", mapping("items")); err == nil {
		t.Fatal("unknown dialect")
	}
	if _, err := NewRepositoryFor(PostgreSQL, mapping(strings.Repeat("a", 64))); err == nil {
		t.Fatal("truncated identifier")
	}
	if _, err := repo(t, SQLite, "items").FindForUpdate(t.Context(), nil, 1); err == nil {
		t.Fatal("unsupported lock")
	}
	a, b := repo(t, MySQL, "items"), repo(t, MySQL, "groups").Source()
	deep := Query{}
	for range 9 {
		deep = Query{}.WhereInQuery("id", b, "id", deep)
	}
	for _, q := range []Query{
		deep,
		Query{}.Join(a.Source(), "id", "id"),
		Query{}.Join(b, "id", "not_mapped"),
		Query{}.Join(b, "groups.id", "id"),
		Query{}.Join(b, "id", "id").OrderBy("groups.id DESC", false),
		Query{}.Join(b, "id", "id").Where("groups.other", "=", 1),
		Query{}.LeftJoin(Source{}, "id", "id"),
		Query{}.Join(repo(t, SQLServer, "other").Source(), "id", "id"),
		Query{}.WhereInQuery("id", b, "*", Query{}),
		Query{}.WhereInQuery("id", b, "id", Query{}.Page(1, 0)),
		Query{}.WhereInQuery("id", b, "id", Query{}.Where("items.id", "=", 1)),
	} {
		if _, _, err := a.Paginate(t.Context(), nil, q); err == nil {
			t.Fatalf("accepted %#v", q)
		}
	}
	for _, call := range [][2]string{{"unknown", "id"}, {"SUM", "*"}, {"AVG", "id)"}, {"COUNT", "groups.id"}} {
		if err := a.Aggregate(t.Context(), nil, Query{}, call[0], call[1], new(int64)); err == nil {
			t.Fatal(call)
		}
	}
}

func TestLiveDialectQuery(t *testing.T) {
	if os.Getenv("M9_LIVE") != "1" {
		t.Skip("requires disposable MySQL")
	}
	pool, closeDB, err := orderstore.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	table := fmt.Sprintf("hf_query_%d", time.Now().UnixNano())
	other := table + "_other"
	a, b := repo(t, MySQL, table), repo(t, MySQL, other)
	for _, name := range []string{table, other} {
		if _, err = pool.ExecContext(ctx, "CREATE TABLE "+name+" (id INT PRIMARY KEY,label VARCHAR(64) NOT NULL) ENGINE=InnoDB"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			if _, err := pool.ExecContext(cleanup, "DROP TABLE "+name); err != nil {
				t.Error(err)
			}
		}()
	}
	const label = "O'Neil ?"
	for _, r := range []Repository[item]{a, b} {
		for i, v := range []string{label, label, "B"} {
			if err := r.Insert(ctx, pool, i+1, item{Label: v}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := a.Insert(ctx, pool, 4, item{Label: "orphan"}); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	locked, err := a.FindForUpdate(ctx, tx, 1)
	if err != nil || locked.Label != label {
		t.Fatal(locked, err)
	}
	left := Query{}.LeftJoin(b.Source(), "label", "label")
	if n, err := a.Count(ctx, tx, left); err != nil || n != 6 {
		t.Fatal(n, err)
	}
	var missing sql.NullInt64
	if err := a.Aggregate(ctx, tx, left.Where(other+".id", "=", nil), "MAX", other+".id", &missing); err != nil || missing.Valid {
		t.Fatal(missing, err)
	}
	calls := 0
	bind := valueFunc(func() (driver.Value, error) { calls++; return label, nil })
	q := Query{}.Join(b.Source(), "id", "id").WhereInQuery("id", b.Source(), "id", Query{}.Where("label", "=", bind)).OrderBy("id", true).Page(1, 1)
	rows, total, err := a.Paginate(ctx, tx, q)
	if err != nil || calls != 1 || total != 2 || len(rows) != 1 || rows[0].ID != 1 {
		t.Fatal(rows, total, err, calls)
	}
	var sum int64
	if err := a.Aggregate(ctx, tx, q, "SUM", other+".id", &sum); err != nil || sum != 3 {
		t.Fatal(sum, err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	t.Log("MySQL: inner/left joins, nested IN, aggregate NULL and SUM, transactional count=2 page=1, FOR UPDATE")
}
