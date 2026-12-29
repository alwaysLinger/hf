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

func guard(key string) error {
	if key == "private" {
		return errors.New("denied")
	}
	return nil
}

var _ = aop.Bind(aop.Match("Reader.ReadOne", "Reader.ReadThrough"), aop.Around(audit, 100))
var _ = aop.Require(aop.Bind((*Reader).ReadOne, aop.Before(guard, 10)))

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
