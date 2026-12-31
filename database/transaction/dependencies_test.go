package transaction_test

import (
	"database/sql"
	"slices"
	"testing"

	_ "github.com/hyperf/hf/database"
	"github.com/hyperf/hf/internal/deptest"
	_ "github.com/hyperf/hf/orm"
)

// Driver-specific tests run in database and interop/orderstore so they cannot
// register MySQL in this test binary before the application picks its driver.
func TestDriverIndependentTransactions(t *testing.T) {
	if slices.Contains(sql.Drivers(), "mysql") {
		t.Fatal("importing transaction, database or ORM registered MySQL")
	}
	const (
		root  = "github.com/hyperf/hf/"
		mysql = "github.com/go-sql-driver/mysql"
		redis = "github.com/redis/go-redis/v9"
	)
	t.Run("transaction", func(t *testing.T) {
		deptest.Check(t, root+"database/transaction")
	})
	t.Run("consumers", func(t *testing.T) {
		for _, pkg := range []string{"database", "orm", "hftest/factory", "elasticsearch/projection"} {
			deptest.Check(t, root+pkg, mysql, redis, root+"interop/...")
		}
	})
	t.Run("orderqueue", func(t *testing.T) {
		deptest.Check(t, root+"interop/orderqueue", mysql, root+"interop/orderstore/...")
	})
}
