package database

import (
	"slices"
	"testing"
)

func TestGroupKeysSQL(t *testing.T) {
	for _, tc := range []struct {
		d                Dialect
		key, from, count string
	}{
		{MySQL, "`id`", " FROM `order` WHERE `label` = ? AND `id` IN (?, ?) GROUP BY `id`", "COUNT"},
		{SQLite, `"id"`, ` FROM "order" WHERE "label" = ? AND "id" IN (?, ?) GROUP BY "id"`, "COUNT"},
		{PostgreSQL, `"id"`, ` FROM "order" WHERE "label" = $1 AND "id" IN ($2, $3) GROUP BY "id"`, "COUNT"},
		{SQLServer, "[id]", " FROM [order] WHERE [label] = @p1 AND [id] IN (@p2, @p3) GROUP BY [id]", "COUNT_BIG"},
	} {
		s := repo(t, tc.d, "order").Source()
		q := Query{}.Where("label", "=", "a'b").WhereIn("id", 10, 20)
		for _, count := range []bool{true, false} {
			want := "SELECT " + tc.key
			if count {
				want += ", " + tc.count + "(*)"
			}
			got, args, err := s.GroupKeysSQL(q, "id", count)
			if err != nil || got != want+tc.from || !slices.Equal(args, []any{"a'b", 10, 20}) {
				t.Fatal(tc.d, got, args, err)
			}
		}
		for _, invalid := range []Query{q.OrderBy("id", true), q.Page(1, 0), q.Join(s, "id", "id"), q.WhereInQuery("id", s, "id", Query{}), q.Where("other", "=", 1)} {
			if _, _, err := s.GroupKeysSQL(invalid, "id", false); err == nil {
				t.Fatal("accepted incompatible query", invalid)
			}
		}
		if _, _, err := s.GroupKeysSQL(q, "id, label", true); err == nil {
			t.Fatal("accepted unmapped group column")
		}
	}
}
