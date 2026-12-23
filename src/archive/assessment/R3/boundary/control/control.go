package control

import "context"

func store(ctx context.Context)   { _ = ctx.Err() }
func Discard(ctx context.Context) { store(context.Background()) }
