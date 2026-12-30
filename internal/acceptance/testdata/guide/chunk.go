package app

import (
	"context"
	"encoding/json"
	"io"

	"github.com/hyperf/hf/database"
)

func exportProducts[T any](ctx context.Context, db database.Executor, repo database.Repository[T], dst io.Writer) error {
	q := database.Query{}.Where("category_id", "=", 7).Where("deleted_at", "=", nil)
	enc := json.NewEncoder(dst)
	return repo.ChunkByID(ctx, db, q, 2, func(batch []T) (bool, error) {
		for _, product := range batch {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			if err := enc.Encode(product); err != nil {
				return false, err
			}
		}
		return true, nil
	})
}
