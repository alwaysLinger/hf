package app

import (
	"context"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/orm"
)

func cupCounts[T any](ctx context.Context, db database.Executor, products orm.Model[T, uint64], ids []uint64) (map[uint64]int64, error) {
	q := database.Query{}.Where("title", "=", "茶杯")
	return orm.WithCount(ctx, db, products, q, "category_id", ids)
}

func hasCups[T any](ctx context.Context, db database.Executor, products orm.Model[T, uint64], ids []uint64) (map[uint64]bool, error) {
	q := database.Query{}.Where("title", "=", "茶杯")
	return orm.WithExists(ctx, db, products, q, "category_id", ids)
}
