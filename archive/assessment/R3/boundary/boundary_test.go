package boundary

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRollback(t *testing.T) {
	for _, c := range []struct {
		name  string
		f     func(context.Context, *sql.DB) error
		leads int
		busy  bool
	}{
		{"correct", Correct, 0, false}, {"first", WrongFirst, 1, false}, {"second", WrongSecond, 0, true}, {"typed", Typed, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, e := sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "tx.db")+"?_journal_mode=WAL&_busy_timeout=35&_txlock=deferred")
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			db.SetMaxOpenConns(2)
			if _, e = db.Exec("CREATE TABLE leads(id INTEGER PRIMARY KEY);CREATE TABLE outbox(id INTEGER PRIMARY KEY);"); e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			e = c.f(ctx, db)
			var n, m int
			if err := db.QueryRow("SELECT (SELECT count(*) FROM leads),(SELECT count(*) FROM outbox)").Scan(&n, &m); err != nil {
				t.Fatal(err)
			}
			t.Logf("error=%v leads=%d outbox=%d", e, n, m)
			if n != c.leads || m != 0 || (c.busy && (e == nil || !strings.Contains(e.Error(), "locked"))) || (!c.busy && !errors.Is(e, abort)) {
				t.Fatal("outcome changed", e, n, m)
			}
		})
	}
}
