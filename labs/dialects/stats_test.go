package dialects

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/interop/orderstore"
	"github.com/hyperf/hf/orm"
)

func TestRelationStatsSQLite(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	check(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	exerciseRelationStats(t, db, database.SQLite)
}

func TestRelationStatsMySQL(t *testing.T) {
	if os.Getenv("M27_LIVE") != "1" {
		t.Skip("requires disposable MySQL")
	}
	db, closeDB, err := orderstore.Open()
	check(t, err)
	defer closeDB()
	exerciseRelationStats(t, db, database.MySQL)
}

func TestRelationStatsPostgreSQL(t *testing.T) {
	if os.Getenv("M27_LIVE") != "1" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := sql.Open("postgres", pgLab)
	check(t, err)
	defer db.Close()
	exerciseRelationStats(t, db, database.PostgreSQL)
}

// Inspect the actual projection as well as the number of round trips.
type statsReader struct {
	*sql.DB
	binds   []int
	columns int
}

func (r *statsReader) QueryContext(ctx context.Context, stmt string, args ...any) (*sql.Rows, error) {
	r.binds = append(r.binds, len(args))
	rows, err := r.DB.QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, err
	}
	cols, err := rows.Columns()
	if err != nil {
		rows.Close()
		return nil, err
	}
	if len(cols) != r.columns {
		rows.Close()
		return nil, fmt.Errorf("selected %v, expected %d columns", cols, r.columns)
	}
	return rows, nil
}

func (r *statsReader) QueryRowContext(ctx context.Context, stmt string, args ...any) *sql.Row {
	r.binds = append(r.binds, len(args))
	return r.DB.QueryRowContext(ctx, stmt, args...)
}

func exerciseRelationStats(t *testing.T, db *sql.DB, dialect database.Dialect) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	table := fmt.Sprintf("refunds_%d", time.Now().UnixNano())
	_, err := db.ExecContext(ctx, "CREATE TABLE "+table+" (id BIGINT PRIMARY KEY, order_id BIGINT NOT NULL, tenant_id BIGINT NOT NULL, deleted_at BIGINT NULL)")
	check(t, err)
	defer func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		check(t, err)
	}()
	_, err = db.ExecContext(ctx, "INSERT INTO "+table+` VALUES
		(1,1,7,NULL), (2,1,7,NULL), (3,1,8,NULL), (4,2,8,NULL), (5,3,7,123),
		(6,50,7,NULL), (7,50,7,123), (8,500,7,NULL), (9,501,7,NULL), (10,502,7,NULL)`)
	check(t, err)
	type refund struct {
		ID, OrderID, TenantID int64
		Deleted               sql.NullInt64
	}
	repo, err := database.NewRepositoryFor(dialect, database.Model[refund]{
		Table: table, Key: "id", Columns: []string{"order_id", "tenant_id", "deleted_at"},
		Values: func(v refund) []any { return []any{v.OrderID, v.TenantID, v.Deleted} },
		Dest:   func(v *refund) []any { return []any{&v.ID, &v.OrderID, &v.TenantID, &v.Deleted} },
	})
	check(t, err)
	model, err := orm.New(repo, orm.Options[refund, int64]{
		Key: func(v refund) int64 { return v.ID }, DeletedAt: "deleted_at",
		Deleted: func(v refund) bool { return v.Deleted.Valid },
		Mark: func(v *refund, at *time.Time) {
			v.Deleted = sql.NullInt64{}
			if at != nil {
				v.Deleted = sql.NullInt64{Int64: at.Unix(), Valid: true}
			}
		},
	})
	check(t, err)
	// Build the oracle from unfiltered detail rows, independent of model scopes.
	details, err := repo.List(ctx, db, database.Query{})
	check(t, err)
	if len(details) != 10 {
		t.Fatal("unexpected detail count", len(details))
	}
	q := database.Query{}.Where("tenant_id", "=", 7)
	// Exercise the portable 999-parameter budget with the first 500 keys,
	// a tenant ID and 498 detail IDs covering every row in the fixture.
	detailIDs := make([]any, 498)
	for i := range detailIDs {
		detailIDs[i] = i + 1
	}
	keys := make([]int64, 501)
	for i := range keys {
		keys[i] = int64(i + 1)
	}
	for _, tc := range []struct {
		name        string
		orders      []int64
		filter      database.Query
		withDeleted bool
		binds       []int
	}{
		{"page", keys[:50], q, false, []int{51}},
		{"with_deleted", keys[:50], q, true, []int{51}},
		{"empty", nil, q, false, nil},
		{"duplicate", append(keys[:500:500], 1), q, false, []int{501}},
		{"second_batch", keys, q, false, []int{501, 2}},
		{"bind_limit", keys, q.WhereIn("id", detailIDs...), false, []int{999, 500}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := model
			if tc.withDeleted {
				source = source.WithDeleted()
			}
			want := make(map[int64]int64)
			for _, id := range tc.orders {
				want[id] = 0
			}
			for _, row := range details {
				if _, ok := want[row.OrderID]; ok && row.TenantID == 7 && (tc.withDeleted || !row.Deleted.Valid) {
					want[row.OrderID]++
				}
			}
			countDB, existsDB := &statsReader{DB: db, columns: 2}, &statsReader{DB: db, columns: 1}
			counts, err := orm.WithCount(ctx, countDB, source, tc.filter, "order_id", tc.orders)
			check(t, err)
			exists, err := orm.WithExists(ctx, existsDB, source, tc.filter, "order_id", tc.orders)
			check(t, err)
			if !slices.Equal(countDB.binds, tc.binds) || !slices.Equal(existsDB.binds, tc.binds) {
				t.Fatalf("parameters per query: count %v, exists %v, want %v each", countDB.binds, existsDB.binds, tc.binds)
			}
			if len(counts) != len(want) || len(exists) != len(want) {
				t.Fatalf("count keys %d, exists keys %d, want %d each", len(counts), len(exists), len(want))
			}
			for id, n := range want {
				count, hasCount := counts[id]
				found, hasExists := exists[id]
				if !hasCount || !hasExists || count != n || found != (n > 0) {
					t.Fatalf("order %d: count %d (%t), exists %t (%t), want %d refunds", id, count, hasCount, found, hasExists, n)
				}
			}
			t.Logf("%s orders %d distinct %d count queries %d exists queries %d parameters %v", dialect, len(tc.orders), len(want), len(countDB.binds), len(existsDB.binds), tc.binds)
		})
	}
}
