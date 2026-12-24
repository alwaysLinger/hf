package orm

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/huangdijia/hyperf-go/src/database"
)

// Loader fetches all related rows for the supplied unique keys.
// It must not issue one query per key.
type Loader[K comparable, T any] func(context.Context, []K) ([]T, error)

// Lister is satisfied by both database.Repository and Model.
type Lister[T any] interface {
	List(context.Context, database.Executor, database.Query) ([]T, error)
}

// Batch loads in groups of 500 keys. A full 500-row page causes another
// query. Use a stable transaction snapshot when multiple pages are possible.
func Batch[K comparable, T any](db database.Executor, source Lister[T], column string) Loader[K, T] {
	return func(ctx context.Context, keys []K) ([]T, error) {
		const size = 500
		var out []T
		for chunk := range slices.Chunk(keys, size) {
			args := make([]any, len(chunk))
			for i, k := range chunk {
				args[i] = k
			}
			q := database.Query{}.WhereIn(column, args...)
			for offset := 0; ; offset += size {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				rows, err := source.List(ctx, db, q.Page(size, offset))
				if err != nil {
					return nil, err
				}
				out = append(out, rows...)
				if len(rows) < size {
					break
				}
			}
		}
		return out, nil
	}
}

var ErrCardinality = errors.New("orm: expected at most one related row")

func related[K comparable, T any](ctx context.Context, keys []K, load Loader[K, T], key func(T) K) ([]T, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if load == nil || key == nil {
		return nil, errors.New("orm: loader and key selector required")
	}
	if len(keys) == 0 {
		return nil, nil
	}
	seen := make(map[K]bool, len(keys))
	distinct := make([]K, 0, len(keys))
	for _, k := range keys {
		if !seen[k] {
			distinct = append(distinct, k)
			seen[k] = true
		}
	}
	rows, err := load(ctx, distinct)
	if err != nil {
		return nil, err
	}
	for _, v := range rows {
		if !seen[key(v)] {
			return nil, errors.New("orm: loader returned unrelated row")
		}
	}
	return rows, ctx.Err()
}

// HasOne omits absent keys and rejects multiple matches for a parent.
// Pass the target primary key selector for a belongs-to association.
func HasOne[K comparable, T any](ctx context.Context, keys []K, load Loader[K, T], owner func(T) K) (map[K]T, error) {
	rows, err := related(ctx, keys, load, owner)
	if err != nil {
		return nil, err
	}
	result := make(map[K]T, len(rows))
	for _, v := range rows {
		k := owner(v)
		if _, ok := result[k]; ok {
			return nil, ErrCardinality
		}
		result[k] = v
	}
	return result, nil
}

// HasMany preserves loader order. An unmatched parent gets an empty slice.
func HasMany[K comparable, T any](ctx context.Context, keys []K, load Loader[K, T], owner func(T) K) (map[K][]T, error) {
	rows, err := related(ctx, keys, load, owner)
	if err != nil {
		return nil, err
	}
	result := make(map[K][]T, len(keys))
	for _, k := range keys {
		result[k] = []T{}
	}
	for _, v := range rows {
		k := owner(v)
		result[k] = append(result[k], v)
	}
	return result, nil
}

// ManyToMany loads the pivot set once, then fetches distinct target IDs.
// Keep pivot order and multiplicity. Missing or hidden targets are skipped.
func ManyToMany[K, F comparable, P, T any](ctx context.Context, keys []K, pivots Loader[K, P], pair func(P) (K, F), targets Loader[F, T], key func(T) F) (map[K][]T, error) {
	if pair == nil {
		return nil, errors.New("orm: pivot selector required")
	}
	links, err := related(ctx, keys, pivots, func(p P) K { k, _ := pair(p); return k })
	if err != nil {
		return nil, fmt.Errorf("orm pivot: %w", err)
	}
	ids := make([]F, len(links))
	for i, p := range links {
		_, ids[i] = pair(p)
	}
	lookup, err := HasOne(ctx, ids, targets, key)
	if err != nil {
		return nil, fmt.Errorf("orm targets: %w", err)
	}
	result := make(map[K][]T, len(keys))
	for _, k := range keys {
		result[k] = []T{}
	}
	for _, p := range links {
		k, id := pair(p)
		if row, ok := lookup[id]; ok {
			result[k] = append(result[k], row)
		}
	}
	return result, nil
}
