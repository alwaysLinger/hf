package catalog

import (
	"context"
	"errors"
	"strings"

	"github.com/hyperf/hf/aop"
)

type Label struct {
	Prefix string
}

var _ = aop.OnAnnotation[Label](aop.Func(normalize), aop.WithPriority(50), aop.WithRequireContext())
var _ = aop.Weave((*Reader).ReadOne, aop.WithAnnotation(Label{Prefix: "checked:"}))

// The outer audit and inner guard are the same ones used in the handbook.
// Only a padded key is decorated, so the original contract tests still apply.
func normalize(ctx context.Context, p aop.Point) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	label, tagged := aop.Annotation[Label](p)
	if !tagged {
		return errors.New("missing label")
	}
	key := aop.Arg[string](p, "key")
	trimmed := strings.TrimSpace(key)
	aop.SetArg(p, "key", trimmed)
	err := p.Proceed()
	if err != nil || key == trimmed {
		return err
	}
	result, ok := aop.Result[string](p)
	if !ok {
		return errors.New("missing result")
	}
	aop.SetResult(p, label.Prefix+result)
	return nil
}
