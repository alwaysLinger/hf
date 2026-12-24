package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/huangdijia/hyperf-go/src/cmd/hf/internal/mysqlmeta"
)

func TestIntrospectMapping(t *testing.T) {
	cols := []mysqlmeta.Column{
		{Name: "title", DataType: "varchar", Nullable: "NO"},
		{Name: "id", DataType: "bigint", ColumnType: "bigint unsigned", Primary: true, Extra: "auto_increment", Nullable: "NO"},
		{Name: "enabled", DataType: "tinyint", ColumnType: "tinyint(1)", Nullable: "NO"},
		{Name: "status", DataType: "tinyint", ColumnType: "tinyint(1)", Nullable: "NO"},
		{Name: "stock", DataType: "int", Nullable: "NO"},
		{Name: "created_at", DataType: "timestamp", Nullable: "NO", Extra: "DEFAULT_GENERATED"},
		{Name: "deleted_at", DataType: "datetime", Nullable: "YES"},
		{Name: "icon", DataType: "varbinary", Nullable: "NO"},
	}
	spec, err := mysqlSpec(cols, []string{"enabled"})
	if err != nil || spec != "id:uint64,title:string,enabled:bool,status:int64,stock:int64,created_at:time,deleted_at:nulltime,icon:bytes" {
		t.Fatal(spec, err)
	}
	mapped, err := parseSchema("items", spec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = renderModel("Item", "items", mapped); err != nil {
		t.Fatal(err)
	}
	for _, c := range []mysqlmeta.Column{
		{Name: "id2", DataType: "int", Primary: true, Nullable: "NO"},
		{Name: "price", DataType: "decimal", Nullable: "NO"},
		{Name: "generated", DataType: "int", Extra: "VIRTUAL GENERATED", Nullable: "NO"},
		{Name: "nullable", DataType: "int", Nullable: "YES"},
		{Name: "bad:int64,id2", DataType: "int", Nullable: "NO"},
	} {
		if v, err := mysqlSpec(append(slices.Clone(cols), c), nil); err == nil {
			t.Fatal("accepted", v)
		}
	}
	for _, fields := range [][]string{{"title"}, {"id"}, {"missing"}, {"enabled", "enabled"}, {""}} {
		if v, err := mysqlSpec(cols, fields); err == nil {
			t.Fatal("accepted", fields, v)
		}
	}
	if _, err := mysqlSpec(cols[2:], nil); err == nil {
		t.Fatal("no primary key")
	}
	t.Log("single primary first; unsigned, bool opt-in, numeric tinyint, time, nullable time, binary; lossy mappings refused")
}

func TestIntrospectInput(t *testing.T) {
	t.Setenv(schemaDSN, "")
	for _, args := range [][]string{{"Item", "items"}, {"Item", "items;SELECT"}, {"../Item", "items"}, {"Item", "items", "--dsn=secret"}} {
		if err := run(append([]string{"make", "model", "--from-db"}, args...)); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("bad input not rejected safely")
		}
	}
	// A stub Go command records only whether the variable was visible.
	bin := t.TempDir()
	t.Setenv(schemaDSN, "do-not-print")
	t.Setenv("PATH", bin)
	t.Setenv("SEEN", filepath.Join(bin, "child"))
	script := `#!/bin/sh
[ -z "${HF_MYSQL_DSN+x}" ] && echo clean > "$SEEN"
exit 1
`
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"make", "model", "--from-db", "Item", "items"}); err == nil || strings.Contains(err.Error(), "do-not-print") {
		t.Fatal("expected clean build failure")
	}
	if result, err := os.ReadFile(os.Getenv("SEEN")); err != nil || string(result) != "clean\n" || os.Getenv(schemaDSN) != "do-not-print" {
		t.Fatal("unexpected build environment", err)
	}
}
