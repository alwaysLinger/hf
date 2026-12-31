package dialects

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/interop/orderstore"
	"github.com/hyperf/hf/orm"
)

func TestCreateEventsSQLite(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "events.db"))
	check(t, err)
	defer db.Close()
	exerciseCreateEvents(t, db, database.SQLite)
	t.Run("one key per operation", func(t *testing.T) { checkWriteKey(t, db) })
}

func TestCreateEventsMySQL(t *testing.T) {
	if os.Getenv("M27_LIVE") != "1" {
		t.Skip("requires disposable MySQL")
	}
	db, closeDB, err := orderstore.Open()
	check(t, err)
	defer closeDB()
	exerciseCreateEvents(t, db, database.MySQL)
}

func exerciseCreateEvents(t *testing.T, db *sql.DB, dialect database.Dialect) {
	ctx := t.Context()
	table := "created_" + strings.ToLower(rand.Text())
	ddl := "(id INTEGER PRIMARY KEY ON CONFLICT IGNORE, body BLOB UNIQUE ON CONFLICT IGNORE, label TEXT NOT NULL ON CONFLICT REPLACE DEFAULT 'db', source INTEGER DEFAULT 42)"
	if dialect == database.MySQL {
		ddl = "(id INTEGER PRIMARY KEY, body VARBINARY(32) UNIQUE, label CHAR(12) NOT NULL DEFAULT 'db', source INTEGER DEFAULT 42) ENGINE=InnoDB"
	}
	_, err := db.ExecContext(ctx, "CREATE TABLE "+table+ddl)
	check(t, err)
	defer db.ExecContext(ctx, "DROP TABLE "+table)
	// Reserve an independent connection before the transaction starts.
	reader, err := db.Conn(ctx)
	check(t, err)
	defer reader.Close()
	type row struct {
		ID    int
		Body  []byte
		Label string
	}
	repo, err := database.NewRepositoryFor(dialect, database.Model[row]{
		Table: table, Key: "id", Columns: []string{"body", "label"},
		Values: func(r row) []any {
			var label any = r.Label
			if dialect == database.SQLite && r.Label == "" {
				label = nil
			}
			return []any{r.Body, label}
		},
		Dest: func(r *row) []any { return []any{&r.ID, &r.Body, &r.Label} },
	})
	check(t, err)
	var provisional, committed []row
	m, err := orm.New(repo, orm.Options[row, int]{
		Key: func(v row) int { return v.ID },
		On: func(_ context.Context, e orm.Event, v *row) error {
			if e == orm.Created {
				snapshot := *v
				snapshot.Body = bytes.Clone(v.Body)
				provisional = append(provisional, snapshot)
			}
			return nil
		},
		AfterCommit: func(_ context.Context, e orm.Event, v row) error {
			if e == orm.Created {
				committed = append(committed, v)
			}
			return nil
		},
	})
	check(t, err)
	in := row{ID: 1, Body: []byte("b")}
	// CHAR is normalized by the engine.
	if dialect == database.MySQL {
		in.Label = "db   "
	}
	out := transaction.Within(ctx, db, func(s *transaction.Scope) error {
		if err := m.Create(ctx, s, in); err != nil {
			return err
		}
		if len(committed) != 0 {
			return errors.New("early commit event")
		}
		in.Body[0] = 'c'
		return nil
	})
	check(t, out.Err)
	var observed row
	var source int
	check(t, reader.QueryRowContext(ctx, "SELECT id,body,label,source FROM "+table+" WHERE id=1").Scan(&observed.ID, &observed.Body, &observed.Label, &source))
	if string(observed.Body) != "b" || observed.Label != "db" || source != 42 {
		t.Fatal("unexpected stored values", observed, source)
	}
	if len(provisional) != 1 || len(committed) != 1 {
		t.Fatal("wrong event counts", provisional, committed)
	}
	t.Logf("persisted=%s/%s default=%d created=%s/%s after-commit=%s/%s", observed.Body, observed.Label, source, provisional[0].Body, provisional[0].Label, committed[0].Body, committed[0].Label)
	for _, event := range []row{provisional[0], committed[0]} {
		if observed.ID != event.ID || observed.Label != event.Label || !bytes.Equal(event.Body, observed.Body) {
			t.Error("event differs from stored row", event)
		}
	}
	if dialect == database.SQLite {
		// Both a missing target and an existing key must reject an
		// ignored statement, even when a SELECT by key would succeed.
		for _, ignored := range []row{{ID: 2, Body: []byte("b")}, {ID: 1, Body: []byte("x")}} {
			out = transaction.Within(ctx, db, func(s *transaction.Scope) error { return m.Create(ctx, s, ignored) })
			var rows int
			check(t, reader.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE id=2").Scan(&rows))
			t.Logf("ignored id=%d err=%v rows=%d provisional=%d committed=%d", ignored.ID, out.Err, rows, len(provisional), len(committed))
			if out.Err == nil || rows != 0 || len(provisional) != 1 || len(committed) != 1 {
				t.Error("ignored insert published a creation")
			}
		}
		// An affected count of one cannot prove the target still exists.
		// A failed readback must undo trigger effects inside the savepoint.
		_, err = db.ExecContext(ctx, "CREATE TRIGGER move AFTER INSERT ON "+table+" BEGIN UPDATE "+table+" SET id=100 WHERE id=4; END")
		check(t, err)
		out = transaction.Within(ctx, db, func(s *transaction.Scope) error {
			if err := m.Create(ctx, s, row{ID: 4, Body: []byte("moved")}); !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("missing target: %v", err)
			}
			return nil // commit the outer transaction
		})
		check(t, out.Err)
		var moved int
		check(t, reader.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE id=100").Scan(&moved))
		if moved != 0 || len(provisional) != 1 || len(committed) != 1 {
			t.Fatal("readback failure left effects behind", moved, provisional, committed)
		}
	}
	before, beforeOn := len(committed), len(provisional)
	abort := errors.New("abort")
	out = transaction.Within(ctx, db, func(s *transaction.Scope) error {
		if err := m.Create(ctx, s, row{ID: 3, Body: []byte("z"), Label: "x"}); err != nil {
			return err
		}
		return abort
	})
	var count int
	check(t, reader.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count))
	// On can veto an operation and therefore sees it before the root
	// transaction resolves. Only the commit observer must remain silent.
	if out.State != transaction.RolledBack || !errors.Is(out.Err, abort) || len(committed) != before || count != 1 ||
		len(provisional) != beforeOn+1 || provisional[beforeOn].ID != 3 {
		t.Fatal("rollback", out, provisional, committed, count)
	}
	var updated []row
	update, err := orm.New(repo, orm.Options[row, int]{
		Key: func(v row) int { return v.ID },
		AfterCommit: func(_ context.Context, e orm.Event, v row) error {
			if e == orm.Updated {
				updated = append(updated, v)
			}
			return nil
		},
	})
	check(t, err)
	// The first UPDATE is unchanged, so MySQL can report zero.
	for i, want := range []string{"b", "d"} {
		next := row{ID: 1, Body: []byte(want), Label: "db"}
		out = transaction.Within(ctx, db, func(s *transaction.Scope) error {
			err := update.Update(ctx, s, next)
			next.Body[0] = 'x'
			return err
		})
		check(t, out.Err)
		var stored row
		check(t, reader.QueryRowContext(ctx, "SELECT id,body,label FROM "+table+" WHERE id=1").Scan(&stored.ID, &stored.Body, &stored.Label))
		if out.State != transaction.Committed || string(stored.Body) != want || stored.Label != "db" || len(updated) != i+1 ||
			updated[i].ID != stored.ID || !bytes.Equal(updated[i].Body, stored.Body) || updated[i].Label != stored.Label {
			t.Fatal("update snapshot", out, stored, updated)
		}
	}
}

// A second conversion points at a real but unrelated row. A readback by
// that key would succeed and silently publish an event for the wrong row.
type changingKey struct {
	id    int64
	calls *int
}

func (k changingKey) Value() (driver.Value, error) {
	*k.calls += 1
	if *k.calls > 1 {
		return int64(2), nil
	}
	return k.id, nil
}

func checkWriteKey(t *testing.T, db *sql.DB) {
	ctx := t.Context()
	_, err := db.ExecContext(ctx, "CREATE TABLE keyed (id INTEGER PRIMARY KEY, body TEXT); INSERT INTO keyed VALUES (2, 'other')")
	check(t, err)
	reader, err := db.Conn(ctx)
	check(t, err)
	defer reader.Close()
	type row struct {
		ID   int64
		Body string
	}
	repo, err := database.NewRepositoryFor(database.SQLite, database.Model[row]{
		Table: "keyed", Key: "id", Columns: []string{"body"},
		Values: func(v row) []any { return []any{v.Body} },
		Dest:   func(v *row) []any { return []any{&v.ID, &v.Body} },
	})
	check(t, err)
	var calls int
	var events []row
	model, err := orm.New(repo, orm.Options[row, changingKey]{
		Key:         func(v row) changingKey { return changingKey{v.ID, &calls} },
		AfterCommit: func(_ context.Context, _ orm.Event, v row) error { events = append(events, v); return nil },
	})
	check(t, err)
	for _, tc := range []struct {
		want  row
		write func(*transaction.Scope, row) error
	}{
		{row{1, "created"}, func(s *transaction.Scope, v row) error { return model.Create(ctx, s, v) }},
		{row{1, "updated"}, func(s *transaction.Scope, v row) error { return model.Update(ctx, s, v) }},
		{row{1, "dirty"}, func(s *transaction.Scope, v row) error { return model.UpdateDirty(ctx, s, row{1, "updated"}, v) }},
	} {
		calls, events = 0, nil
		out := transaction.Within(ctx, db, func(s *transaction.Scope) error { return tc.write(s, tc.want) })
		check(t, out.Err)
		var actual, other string
		check(t, reader.QueryRowContext(ctx, "SELECT a.body,b.body FROM keyed a, keyed b WHERE a.id=1 AND b.id=2").Scan(&actual, &other))
		if calls != 1 || len(events) != 1 || events[0] != tc.want || actual != tc.want.Body || other != "other" {
			t.Errorf("want %v, key conversions=%d rows=%q/%q events=%v", tc.want, calls, actual, other, events)
		}
	}
}
