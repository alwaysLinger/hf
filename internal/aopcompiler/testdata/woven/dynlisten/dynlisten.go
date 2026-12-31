package dynlisten

import (
	"context"

	"github.com/hyperf/hf/aop"
	"sample/exthelper"
)

// DynMark triggers a cross-package listener whose implementation falls back dynamically.
type DynMark struct{}

func watch(_ context.Context, p aop.Point) error {
	return exthelper.InspectAndScale(p, "n", 0)
}

var _ = aop.OnAnnotation[DynMark](aop.Func(watch))
