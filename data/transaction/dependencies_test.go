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

// Keep the concrete driver tests in the compatibility package. This binary
// models a client that chooses its own driver.
func TestDriverIndependentTransactions(t *testing.T) {
	if slices.Contains(sql.Drivers(), "mysql") {
		t.Fatal("importing database or ORM registered MySQL")
	}
	cmd := exec.Command("go", "list", "-deps", "-mod=readonly", "github.com/hyperf/hf/database", "github.com/hyperf/hf/orm", "github.com/hyperf/hf/hftest/factory", "github.com/hyperf/hf/scout")
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("list transaction consumers: %v: %s", err, out)
	}
	for _, p := range strings.Fields(string(out)) {
		switch p {
		case "github.com/go-sql-driver/mysql", "github.com/redis/go-redis/v9", "github.com/hyperf/hf/data":
			t.Errorf("unexpected dependency on %s", p)
		}
	}
}
