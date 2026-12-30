package catalog

import (
	"context"
	"errors"
	"strings"

	"github.com/hyperf/hf/aop"
)

type Label string

var format = aop.Annotate[Label](aop.Around(normalize, 50))
var _ = aop.BindWithContext((*Reader).ReadOne, format.With(Label("checked:")))

// The outer audit and inner guard are the same ones used in the handbook.
// Only a padded key is decorated, so the original contract tests still apply.
func normalize(ctx context.Context, p aop.Point) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	label, tagged := aop.Annotation[Label](p)
	key, ok := aop.Arg[string](p, "key")
	if !ok || !tagged {
		return errors.New("missing argument or label")
	}
	trimmed := strings.TrimSpace(key)
	if err := aop.SetArg(p, "key", trimmed); err != nil {
		return err
	}
	err := p.Proceed()
	if !errors.Is(p.Proceed(), aop.ErrNextCalled) {
		return errors.New("second delegation accepted")
	}
	if err != nil || key == trimmed {
		return err
	}
	result, ok := aop.Result[string](p, 0)
	if !ok {
		return errors.New("missing result")
	}
	return aop.SetResult(p, 0, string(label)+result)
}
