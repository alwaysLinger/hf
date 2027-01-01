package dialects

import (
	"context"
	"database/sql"
	"maps"
	"os"
	"testing"
	"time"

	"github.com/hyperf/hf/carbon"
	"github.com/hyperf/hf/carbon/carbonsql"
	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/orm"
)

func TestCarbonSQLite(t *testing.T) {
	// go-sqlite3 decodes DATETIME as time.Time only without a precision suffix.
	exerciseCarbon(t, database.SQLite, "sqlite3", ":memory:", "DATETIME", false)
}

func TestCarbonMySQL(t *testing.T) {
	if os.Getenv("M27_LIVE") != "1" {
		t.Skip("requires disposable MySQL")
	}
	port := os.Getenv("M3_DB_PORT")
	if port == "" {
		port = "13306"
	}
	if port != "13306" && port != "14000" {
		t.Fatal("only local test ports allowed")
	}
	dsn := "m3:m3test@tcp(127.0.0.1:" + port + ")/m3test?loc=UTC&timeout=3s&readTimeout=10s&writeTimeout=3s&parseTime="
	for _, mode := range []string{"true", "false"} {
		t.Run("parseTime="+mode, func(t *testing.T) {
			exerciseCarbon(t, database.MySQL, "mysql", dsn+mode, "DATETIME(6)", mode == "false")
		})
	}
}

func TestCarbonPostgreSQL(t *testing.T) {
	if os.Getenv("M27_LIVE") != "1" {
		t.Skip("requires disposable PostgreSQL")
	}
	// Require the scanner to normalize a driver time with a non-UTC offset.
	exerciseCarbon(t, database.PostgreSQL, "postgres", pgLab+" TimeZone=Asia/Kathmandu", "TIMESTAMPTZ(6)", false)
}

func exerciseCarbon(t *testing.T, dialect database.Dialect, driver, dsn, column string, wantBytes bool) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, err := sql.Open(driver, dsn)
	check(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1) // Keep the temporary table on one session.
	_, err = db.ExecContext(ctx, "CREATE TEMPORARY TABLE hf_carbon (id BIGINT PRIMARY KEY, observed_at "+column+" NULL)")
	check(t, err)

	type row struct {
		ID int64
		At carbonsql.NullTime
	}
	repo, err := database.NewRepositoryFor(dialect, database.Model[row]{
		Table: "hf_carbon", Key: "id", Columns: []string{"observed_at"},
		Values: func(v row) []any { return []any{v.At} },
		Dest:   func(v *row) []any { return []any{&v.ID, &v.At} },
	})
	check(t, err)
	model, err := orm.New(repo, orm.Options[row, int64]{Key: func(v row) int64 { return v.ID }})
	check(t, err)

	// Bypass carbon.New to exercise truncation by the SQL adapter itself.
	local := time.Date(2024, 3, 1, 0, 15, 0, 123456999, time.FixedZone("east", 8*3600))
	utc := time.Date(2024, 2, 29, 16, 15, 0, 123456000, time.UTC)
	input := row{1, carbonsql.NullTime{Time: carbon.Time{Time: local}, Valid: true}}
	check(t, repo.Insert(ctx, db, input.ID, input))
	absent := row{2, carbonsql.NullTime{Time: carbon.New(local)}}
	check(t, repo.Insert(ctx, db, absent.ID, absent))
	var raw any
	check(t, db.QueryRowContext(ctx, "SELECT observed_at FROM hf_carbon WHERE id=2").Scan(&raw))
	if raw != nil {
		t.Fatalf("Valid=false bound %v, want SQL NULL", raw)
	}
	const read = "SELECT observed_at FROM hf_carbon WHERE id=1"
	check(t, db.QueryRowContext(ctx, read).Scan(&raw))
	if wantBytes {
		if b, ok := raw.([]byte); !ok || string(b) != "2024-02-29 16:15:00.123456" {
			t.Fatalf("driver returned %T %v, want UTC datetime bytes", raw, raw)
		}
	} else {
		stamp, ok := raw.(time.Time)
		if !ok || !stamp.Equal(utc) {
			t.Fatalf("driver returned %T %v, want instant %v", raw, raw, utc)
		}
		if _, offset := stamp.Zone(); dialect == database.PostgreSQL && offset != 5*3600+45*60 {
			t.Fatalf("driver offset %d, want +05:45", offset)
		}
	}
	original, err := model.Find(ctx, db, 1)
	check(t, err)
	if original != (row{1, carbonsql.NullTime{Time: carbon.New(utc), Valid: true}}) {
		t.Fatalf("UTC scan: %+v", original)
	}
	var dest carbonsql.NullTime
	check(t, db.QueryRowContext(ctx, "SELECT '2024-03-01T00:15:00.123456999+08:00'").Scan(&dest))
	if dest != original.At {
		t.Fatalf("text scan %+v, want %+v", dest, original.At)
	}
	if err := db.QueryRowContext(ctx, "SELECT 'invalid'").Scan(&dest); err == nil || dest != original.At {
		t.Fatalf("invalid scan changed destination or succeeded: %+v %v", dest, err)
	}

	edit, err := model.Track(original, func(v row) row { return v })
	check(t, err)
	check(t, edit.Replace(input))
	if edit.IsDirty() {
		t.Fatalf("same instant at SQL precision marked dirty: %v", edit.Dirty())
	}
	bad := row{1, carbonsql.NullTime{Valid: true}}
	if err := edit.Replace(bad); err == nil || edit.Current() != input || edit.IsDirty() {
		t.Fatalf("zero time accepted or changed editor: %+v %v", edit.Current(), err)
	}
	save := func(next, want row, value any) {
		t.Helper()
		check(t, edit.Replace(next))
		delta := map[string]any{"observed_at": value}
		if !maps.Equal(edit.Dirty(), delta) {
			t.Fatalf("dirty %v, want %v", edit.Dirty(), delta)
		}
		out := transaction.Within(ctx, db, func(tx *transaction.Scope) error { return edit.Save(ctx, tx) })
		if out.Err != nil || out.State != transaction.Committed {
			t.Fatal(out)
		}
		stored, err := model.Find(ctx, db, 1)
		check(t, err)
		if stored != want || edit.Original() != want || edit.Current() != want || edit.IsDirty() || !maps.Equal(edit.Changes(), delta) {
			t.Fatalf("readback %+v, original %+v, current %+v, dirty %v, changes %v, want %+v", stored, edit.Original(), edit.Current(), edit.Dirty(), edit.Changes(), want)
		}
	}
	updated := utc.Add(time.Microsecond)
	save(row{1, carbonsql.NullTime{Time: carbon.New(local.Add(time.Microsecond)), Valid: true}},
		row{1, carbonsql.NullTime{Time: carbon.New(updated), Valid: true}}, updated)
	save(row{ID: 1}, row{ID: 1}, nil)
	check(t, db.QueryRowContext(ctx, read).Scan(&dest))
	if dest != (carbonsql.NullTime{}) {
		t.Fatalf("NULL did not clear destination: %+v", dest)
	}
}
