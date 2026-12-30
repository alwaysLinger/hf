package orm

import (
	"context"
	"errors"
	"slices"

	"github.com/hyperf/hf/database"
)

// RelationKey is an integer or string key whose SQL equality and scan results
// agree with Go equality. Use a matching collation for string keys.
type RelationKey interface {
	~string | ~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64
}

// WithCount counts related rows per requested foreign key, including zeros.
// Only Where and WhereIn are supported. Model visibility applies, but no
// rows are hydrated and Retrieved hooks do not run. Supply tenant filters
// explicitly. Each statement binds at most 500 distinct keys and at most 999
// parameters in total. Use a snapshot transaction for consistent multi-batch reads.
func WithCount[K RelationKey, T any, ID comparable](ctx context.Context, db database.Executor, m Model[T, ID], q database.Query, column string, keys []K) (map[K]int64, error) {
	return relationStats(ctx, db, m.repo.Source(), m.visible(q), column, keys, true, func(n int64) int64 { return n })
}

// WithExists reports which requested foreign keys have visible rows. It has
// the same filtering and batching rules as WithCount and selects only keys.
func WithExists[K RelationKey, T any, ID comparable](ctx context.Context, db database.Executor, m Model[T, ID], q database.Query, column string, keys []K) (map[K]bool, error) {
	return relationStats(ctx, db, m.repo.Source(), m.visible(q), column, keys, false, func(n int64) bool { return n > 0 })
}

func relationStats[K RelationKey, V any](ctx context.Context, db database.Executor, s database.Source, q database.Query, column string, keys []K, count bool, value func(int64) V) (map[K]V, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	distinct, _ := distinctKeys(keys)
	out := make(map[K]V, len(distinct))
	for batch := range slices.Chunk(distinct, relationBatchSize) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		query, args, err := s.GroupKeysSQL(keyFilter(q, column, batch), column, count)
		if err != nil {
			return nil, err
		}
		if len(args) > 999 {
			return nil, errors.New("orm: relation query exceeds 999 parameters")
		}
		if err := readGroups(ctx, db, query, args, batch, count, value, out); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func readGroups[K RelationKey, V any](ctx context.Context, db database.Executor, query string, args []any, batch []K, count bool, value func(int64) V, out map[K]V) error {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	pending := make(map[K]bool, len(batch))
	for _, k := range batch {
		pending[k] = true
		out[k] = value(0)
	}
	for rows.Next() {
		var k K
		n := int64(1)
		if count {
			err = rows.Scan(&k, &n)
		} else {
			err = rows.Scan(&k)
		}
		if err != nil {
			return err
		}
		if !pending[k] {
			return errors.New("orm: unexpected or duplicate relation key")
		}
		delete(pending, k)
		out[k] = value(n)
	}
	return rows.Err()
}
