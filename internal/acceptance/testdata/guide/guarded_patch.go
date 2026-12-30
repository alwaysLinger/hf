package app

import (
    "context"
    "errors"
    "math"

    "github.com/hyperf/hf/data"
    "github.com/hyperf/hf/database"
    "github.com/hyperf/hf/web"
)

var errConflict = errors.New("resource unavailable or version changed")

func setEnabled[T any](ctx context.Context, tx *data.Scope, repo database.Repository[T],
    id, tenant, version int64, enabled web.Optional[bool], notify data.Hook) error {
    value, present := enabled.Get()
    if !present {
        return nil
    }
    if version < 0 || version == math.MaxInt64 {
        return errors.New("invalid version")
    }
    where := database.Query{}.
        Where("tenant_id", "=", tenant).
        Where("deleted_at", "=", nil).
        Where("version", "=", version)
    changes := map[string]any{"enabled": value, "version": version + 1}
    n, err := repo.UpdateColumnsWhere(ctx, tx, id, where, changes)
    if err != nil {
        return err
    }
    if n != 1 {
        return errConflict
    }
    if notify != nil {
        tx.AfterCommit(notify)
    }
    return nil
}
