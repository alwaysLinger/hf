package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/data"
	"github.com/hyperf/hyperf-go/src/database"
)

func TestReverseDDL(t *testing.T) {
	const head = "CREATE TABLE `items` (\n  `id` bigint NOT NULL AUTO_INCREMENT,\n  PRIMARY KEY (`id`)\n) ENGINE=InnoDB"
	const tail = " DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci"
	for _, counter := range []string{"", " AUTO_INCREMENT=875"} {
		got, err := migrationDDL("items", head+counter+tail)
		if err != nil || got != head+tail {
			t.Fatal(got, err)
		}
	}
	for _, ddl := range []string{"CREATE VIEW items AS SELECT 1", head + tail + "; DROP TABLE other", head + tail + " DATA DIRECTORY='/tmp'", strings.Replace(head+tail, "items", "other", 1)} {
		if _, err := migrationDDL("items", ddl); err == nil {
			t.Fatal("unsafe DDL accepted")
		}
	}
	for _, args := range [][]string{{"01", "items"}, {"1", "foo.bar"}, {"1", "items", "--dsn=secret"}} {
		if err := migrationFromMySQL(args, ""); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("bad input", err)
		}
	}
}

func TestLiveReverseMigration(t *testing.T) {
	if os.Getenv("M27_LIVE") != "1" {
		t.Skip("requires disposable MySQL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, closeDB, err := data.Open()
	must(err)
	defer closeDB()
	table := fmt.Sprintf("reverse_%d", time.Now().UnixNano())
	_, err = db.ExecContext(ctx, "CREATE TABLE "+table+" (id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY, tenant INT NOT NULL, title VARCHAR(90) DEFAULT NULL, price DECIMAL(12,2) DEFAULT 0, UNIQUE KEY uq (tenant,title), KEY by_price (price,id)) ENGINE=InnoDB AUTO_INCREMENT=42 DEFAULT CHARSET=utf8mb4")
	must(err)
	defer db.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
	readDDL := func() string {
		var name, ddl string
		must(db.QueryRowContext(ctx, "SHOW CREATE TABLE "+table).Scan(&name, &ddl))
		got, err := migrationDDL(table, ddl)
		must(err)
		return got
	}
	before := readDDL()
	project := filepath.Join(t.TempDir(), "shop")
	must(run([]string{"new", project, "example.org/shop"}))
	t.Setenv(schemaDSN, "m3:m3test@tcp(127.0.0.1:13306)/m3test")
	must(run([]string{"make", "migration", "--from-db", "27", table, project}))
	t.Setenv(schemaDSN, "")
	const helper = `package main
import ("os"; "encoding/json"; "example.org/shop/migrations")
func main() { json.NewEncoder(os.Stdout).Encode(migrations.V27()) }
`
	must(os.WriteFile(filepath.Join(project, "printddl.go"), []byte(helper), 0600))
	raw, err := goOutput(project, "run", "-mod=readonly", "printddl.go")
	must(err)
	var m database.Migration
	must(json.Unmarshal(raw, &m))
	if m.Version != 27 || m.Up != before || m.Down != "DROP TABLE `"+table+"`" || strings.Contains(m.Up, "AUTO_INCREMENT=") {
		t.Fatal("migration mismatch", m)
	}
	_, err = db.ExecContext(ctx, m.Down)
	must(err)
	_, err = db.ExecContext(ctx, m.Up)
	must(err)
	if after := readDDL(); after != before {
		t.Fatal("table definition changed", after)
	}
	t.Log("recreated table with composite unique and secondary indexes; counter discarded")
}
