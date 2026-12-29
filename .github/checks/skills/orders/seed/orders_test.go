package orders

import (
	"database/sql"
	"os"
	"testing"

	"github.com/hyperf/hf/components/database"
)

// testDB requires a private, empty MySQL schema. Do not run these tests in parallel.
func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("SHOP_TEST_DSN")
	if dsn == "" {
		t.Skip("set SHOP_TEST_DSN to an isolated MySQL test schema")
	}
	db, closeDB, err := database.Open(&database.Options{DSN: dsn, MaxOpen: 16, MaxIdle: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := closeDB(); err != nil {
			t.Error(err)
		}
	})
	create := func(name, columns string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), "CREATE TABLE "+name+" ("+columns+") ENGINE=InnoDB"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := db.Exec("DROP TABLE " + name); err != nil {
				t.Error(err)
			}
		})
	}
	create("shop_order", "id BIGINT PRIMARY KEY, refundable BIGINT NOT NULL, paid BIGINT NOT NULL")
	create("shop_ledger", "kind VARCHAR(16), event_id VARCHAR(64), amount BIGINT NOT NULL, PRIMARY KEY(kind,event_id)")
	if _, err := db.ExecContext(t.Context(), "INSERT INTO shop_order(id,refundable,paid) VALUES (1,1000,0)"); err != nil {
		t.Fatal(err)
	}
	return db
}
