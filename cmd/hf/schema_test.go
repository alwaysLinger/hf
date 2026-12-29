package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSchemaRejections(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.org/empty\n\ngo 1.26.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	const cols = "id:int64,title:string"
	for _, tc := range [][]string{
		{"model", "../Outside", "items", cols},
		{"model", "test", "items", cols},
		{"model", "Item", "items;drop", cols},
		{"model", "Item", "items", "id:int64"},
		{"model", "Item", "items", "id:int64,id:string"},
		{"model", "Item", "items", "id:int64,i_d:string"},
		{"model", "Item", "items", "id:int64,slot:int;hack"},
		{"model", "Item", "items", "id:int64,title)':string"},
		{"model", "Item", "items", "id:bool,title:string"},
		{"model", "Item", strings.Repeat("a", 65), cols},
		{"migration", "0", "items", cols},
		{"migration", "01", "items", cols},
		{"migration", "18446744073709551616", "items", cols},
		{"migration", "../v2", "items", cols},
	} {
		if err := run(append(append([]string{"make"}, tc...), root)); err == nil {
			t.Fatal("accepted", tc)
		}
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	if err := run([]string{"make", "model", "Item", "items", cols, root}); err == nil {
		t.Fatal("expected missing framework import")
	}
	if ls, err := os.ReadDir(root); err != nil || len(ls) != 1 {
		t.Fatal("partial project", ls, err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "models")); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"make", "model", "Item", "items", cols, root}); err == nil || !strings.Contains(err.Error(), "real models directory") {
		t.Fatal(err)
	}
	if ls, err := os.ReadDir(outside); err != nil || len(ls) != 0 {
		t.Fatal("outside write", ls, err)
	}
}

func TestSchemaWorkflow(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOMODCACHE", t.TempDir())
	root := filepath.Join(t.TempDir(), "shop")
	if err := run([]string{"new", root, "example.org/shop"}); err != nil {
		t.Fatal(err)
	}
	const cols = "id:int64,title:string,owner_id:uint64,enabled:bool,data:bytes,created_at:time,deleted_at:nulltime"
	makeFile := func(kind, name string) error { return run([]string{"make", kind, name, "products", cols, root}) }
	for _, tc := range [][]string{{"model", "Product", "models/product_model.go"}, {"migration", "42", "migrations/v42.go"}} {
		if err := makeFile(tc[0], tc[1]); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(root, tc[2])
		old, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if err = makeFile(tc[0], tc[1]); err == nil {
			t.Fatal("overwrote", file)
		}
		if b, e := os.ReadFile(file); e != nil || !bytes.Equal(b, old) {
			t.Fatal("file changed", file, e)
		}
	}
	if err := makeFile("migration", "41"); err == nil || !strings.Contains(err.Error(), "must follow") {
		t.Fatal("version regression", err)
	}
	if err := makeFile("model", "ProductModel"); err == nil || !strings.Contains(err.Error(), "redeclared") {
		t.Fatal("name conflict", err)
	}
	for _, pkg := range []string{"models", "migrations"} {
		if ls, err := os.ReadDir(filepath.Join(root, pkg)); err != nil || len(ls) != 1 {
			t.Fatal("staging residue", ls, err)
		}
	}
	check := `package main
import(
 "reflect"
 "strings"
 "testing"
 "example.org/shop/models"
 "example.org/shop/migrations"
)
func TestMapping(t *testing.T){
 if _,err:=models.ProductRepository();err!=nil{t.Fatal(err)}
 m:=models.ProductModel()
 p:=models.Product{ID:1,Title:"深圳",OwnerID:8,Enabled:true,Data:[]byte{1}}
 if m.Table!="products"||m.Key!="id"||strings.Join(m.Columns,",")!="title,owner_id,enabled,data,created_at,deleted_at"{t.Fatal(m.Table,m.Columns)}
 if !reflect.DeepEqual(m.Values(p),[]any{p.Title,p.OwnerID,p.Enabled,p.Data,p.CreatedAt,p.DeletedAt}){t.Fatal("write order")}
 if !reflect.DeepEqual(m.Dest(&p),[]any{&p.ID,&p.Title,&p.OwnerID,&p.Enabled,&p.Data,&p.CreatedAt,&p.DeletedAt}){t.Fatal("read order")}
 v:=migrations.V42()
 if v.Version!=42||!strings.Contains(v.Up,"BIGINT NOT NULL PRIMARY KEY")||!strings.Contains(v.Up,"DATETIME(6) NULL")||v.Down!="DROP TABLE \x60products\x60"{t.Fatal(v)}
}`
	if err := os.WriteFile(filepath.Join(root, "mapping_test.go"), []byte(check), 0644); err != nil {
		t.Fatal(err)
	}
	if data, err := goOutput(root, "test", "-mod=readonly", "-count=1", "-run", "^TestMapping$", "./..."); err != nil {
		t.Fatal(string(data), err)
	}
	if err := run([]string{"check", root}); err != nil {
		t.Fatal(err)
	}
	t.Log("offline model and migration compiled, mapping order and DDL checked, duplicate names and older versions refused")
}
