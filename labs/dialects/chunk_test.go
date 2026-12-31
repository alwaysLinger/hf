package dialects

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/interop/orderstore"
)

func TestChunkByIDSQLite(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	check(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	exerciseChunks(t, db, database.SQLite)
	t.Run("binary_key", func(t *testing.T) {
		ctx := t.Context()
		_, err := db.ExecContext(ctx, "CREATE TABLE blobs (id BLOB PRIMARY KEY, label TEXT)")
		check(t, err)
		_, err = db.ExecContext(ctx, "INSERT INTO blobs VALUES (x'02','b'), (x'03','c'), (x'01','a')")
		check(t, err)
		type blobRow struct {
			ID    []byte
			Label string
		}
		repo, err := database.NewRepositoryFor(database.SQLite, database.Model[blobRow]{
			Table: "blobs", Key: "id", Columns: []string{"label"},
			Values: func(v blobRow) []any { return []any{v.Label} },
			Dest:   func(v *blobRow) []any { return []any{&v.ID, &v.Label} },
		})
		check(t, err)
		var got []byte
		reader := &chunkReader{DB: db}
		check(t, repo.ChunkByID(ctx, reader, database.Query{}, 1, func(batch []blobRow) (bool, error) {
			if len(batch) != 1 || len(batch[0].ID) != 1 || len(got) >= 3 {
				t.Fatal("unexpected binary key batch", batch)
			}
			got = append(got, batch[0].ID[0])
			batch[0].ID[0] = 0xff // Mutate the backing array, not just the slice header.
			return true, nil
		}))
		if !slices.Equal(got, []byte{1, 2, 3}) || reader.queries != 3 {
			t.Fatalf("binary ids %x queries %d", got, reader.queries)
		}
	})
}

func TestChunkByIDMySQL(t *testing.T) {
	if os.Getenv("M27_LIVE") != "1" {
		t.Skip("requires disposable MySQL")
	}
	db, closeDB, err := orderstore.Open()
	check(t, err)
	defer closeDB()
	exerciseChunks(t, db, database.MySQL)
}

func TestChunkByIDPostgreSQL(t *testing.T) {
	if os.Getenv("M27_LIVE") != "1" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := sql.Open("postgres", pgLab)
	check(t, err)
	defer db.Close()
	exerciseChunks(t, db, database.PostgreSQL)
}

type chunkReader struct {
	*sql.DB
	queries int
}

func (r *chunkReader) QueryContext(ctx context.Context, statement string, args ...any) (*sql.Rows, error) {
	r.queries++
	return r.DB.QueryContext(ctx, statement, args...)
}

func exerciseChunks(t *testing.T, db *sql.DB, dialect database.Dialect) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	table := fmt.Sprintf("chunks_%d", time.Now().UnixNano())
	_, err := db.ExecContext(ctx, "CREATE TABLE "+table+" (id BIGINT PRIMARY KEY, label VARCHAR(20))")
	check(t, err)
	defer func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		check(t, err)
	}()
	repo, err := database.NewRepositoryFor(dialect, database.Model[team]{
		Table: table, Key: "id", Columns: []string{"label"},
		Values: func(v team) []any { return []any{v.Label} },
		Dest:   func(v *team) []any { return []any{&v.ID, &v.Label} },
	})
	check(t, err)
	dbRead := &chunkReader{DB: db}
	check(t, repo.ChunkByID(ctx, dbRead, database.Query{}, 2, func([]team) (bool, error) {
		return false, errors.New("callback on empty table")
	}))
	if dbRead.queries != 1 {
		t.Fatal("empty table queries", dbRead.queries)
	}

	for _, v := range []team{{11, "open"}, {-7, "open"}, {2, "retry"}, {-3, "open"}, {4, "closed"}, {100, "retry"}, {math.MaxInt64, "open"}, {0, "open"}} {
		check(t, repo.Insert(ctx, db, v.ID, v))
	}
	filter := database.Query{}.Where("id", ">=", -3).WhereIn("label", "open", "retry")
	ids := []int64{-3, 0, 2, 11, 100, math.MaxInt64}
	rejected := errors.New("rejected batch")
	for _, tc := range []struct {
		name    string
		size    int
		batches []int
		want    []int64
		err     error
	}{
		{"exact", 2, []int{2, 2, 2}, ids, nil},
		{"tail", 4, []int{4, 2}, ids, nil},
		{"stop", 2, []int{2}, ids[:2], nil},
		{"error", 2, []int{2}, ids[:2], rejected},
		{"cancel", 2, []int{2}, ids[:2], context.Canceled},
		{"delete", 2, []int{2, 2, 2}, ids, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run, stop := context.WithCancel(ctx)
			defer stop()
			reader := &chunkReader{DB: db}
			var got []int64
			var batches []int
			err := repo.ChunkByID(run, reader, filter, tc.size, func(batch []team) (bool, error) {
				batches = append(batches, len(batch))
				if len(batch) == 0 || len(batches) > len(tc.batches) {
					return false, errors.New("unexpected batch")
				}
				for _, row := range batch {
					got = append(got, row.ID)
					if tc.name == "delete" {
						n, err := repo.Delete(run, db, row.ID)
						check(t, err)
						if n != 1 {
							t.Fatal("failed to delete", row.ID)
						}
					}
				}
				// The next boundary must already be independent of the callback.
				batch[len(batch)-1].ID = math.MaxInt64
				switch tc.name {
				case "stop":
					return false, nil
				case "error":
					return true, rejected
				case "cancel":
					stop()
				}
				return true, nil
			})
			if !errors.Is(err, tc.err) || !slices.Equal(got, tc.want) || !slices.Equal(batches, tc.batches) || reader.queries != len(tc.batches) {
				t.Fatalf("ids %v batches %v queries %d error %v", got, batches, reader.queries, err)
			}
			if tc.name == "delete" {
				left, err := repo.List(ctx, db, database.Query{})
				check(t, err)
				if !slices.Equal(left, []team{{-7, "open"}, {4, "closed"}}) {
					t.Fatal("remaining rows", left)
				}
			}
			t.Logf("%s ids %v batches %v queries %d", dialect, got, batches, reader.queries)
		})
	}
}
