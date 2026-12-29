package main

import (
	"reflect"
	"testing"
)

func TestFallback(t *testing.T) {
	p := compile(fixture{Columns: []string{"*"}, Offset: 2})
	if p.SQL != "select * from [dbo].[orders] order by (SELECT 0) offset 2 rows" {
		t.Fatal(p.SQL)
	}
}
func TestBindings(t *testing.T) {
	p := compile(fixture{Columns: []string{"x]y"}, Where: [][]any{{"memo", "=", nil}, {"a", "=", "中文"}, {"b", "=", 8}}})
	if p.SQL != "select [x]]y] from [dbo].[orders] where [memo] is null and [a] = ? and [b] = ?" || !reflect.DeepEqual(p.Params, []any{"中文", 8}) {
		t.Fatal(p)
	}
}
