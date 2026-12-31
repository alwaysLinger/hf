package transaction_test

import (
	"database/sql"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	_ "github.com/hyperf/hf/database"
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
	for _, tc := range []struct {
		name      string
		packages  []string
		forbidden []string
	}{
		{"transaction", []string{"."}, []string{mysql, redis, root + "database", root + "interop/orderstore", root + "interop/orderqueue"}},
		{"consumers", []string{root + "database", root + "orm", root + "hftest/factory", root + "elasticsearch/projection"}, []string{mysql, redis, root + "interop/orderstore", root + "interop/orderqueue"}},
		{"orderqueue", []string{root + "interop/orderqueue"}, []string{mysql, root + "interop/orderstore"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"list", "-deps", "-mod=readonly"}, tc.packages...)
			cmd := exec.CommandContext(t.Context(), "go", args...)
			cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("list dependencies: %v: %s", err, out)
			}
			for dep := range strings.FieldsSeq(string(out)) {
				if slices.Contains(tc.forbidden, dep) {
					t.Errorf("unexpected dependency on %s", dep)
				}
			}
		})
	}
}
