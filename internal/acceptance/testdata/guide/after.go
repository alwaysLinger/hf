package catalog

import (
	"context"
	"errors"
	"log/slog"

	"github.com/hyperf/hf/aop"
)

type Reader struct{}

func NewReader() *Reader { return &Reader{} }

func audit(ctx context.Context, p aop.Point) error {
	name := p.Meta().Method
	slog.InfoContext(ctx, "begin", "method", name)
	defer slog.InfoContext(ctx, "end", "method", name)
	return p.Proceed()
}

func guard(_ context.Context, p aop.Point) error {
	if aop.Arg[string](p, "key") == "private" {
		return errors.New("denied")
	}
	return p.Proceed()
}

var _ = aop.Weave(
	aop.Match("Reader.ReadOne", "Reader.ReadThrough"),
	aop.WithAspect(aop.Func(audit)),
	aop.WithPriority(100),
)
var _ = aop.Require(aop.Weave(
	(*Reader).ReadOne,
	aop.WithAspect(aop.Func(guard)),
	aop.WithPriority(10),
	aop.WithRequireError(),
))

func (r *Reader) ReadOne(_ context.Context, key string) (string, error) {
	return "item:" + key, nil
}

func (r *Reader) ReadThrough(ctx context.Context, key string) (string, error) {
	return r.ReadOne(ctx, key)
}

//hyperf:command catalog read
func Read(ctx context.Context, args []string, reader *Reader) (string, error) {
	if len(args) != 1 {
		return "", errors.New("expected one key")
	}
	return reader.ReadThrough(ctx, args[0])
}
