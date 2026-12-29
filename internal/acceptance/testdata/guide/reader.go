package catalog

import (
	"context"
	"errors"
	"log/slog"

	"github.com/hyperf/hf/aspect"
)

type Reader struct{}
type read = aspect.Method[string, string]

func NewReader() *Reader { return &Reader{} }

//hyperf:weave rule 100 Read* ReadOne
func (r *Reader) audit(name string, next read) read {
	return func(ctx context.Context, key string) (string, error) {
		slog.InfoContext(ctx, "begin", "method", name)
		defer slog.InfoContext(ctx, "end", "method", name)
		return next(ctx, key)
	}
}

//hyperf:weave rule 10 ReadOne
func (r *Reader) guard(_ string, next read) read {
	return func(ctx context.Context, key string) (string, error) {
		if key == "private" {
			return "", errors.New("denied")
		}
		return next(ctx, key)
	}
}

//hyperf:weave ReadOne rules
func (r *Reader) readOne(_ context.Context, key string) (string, error) {
	return "item:" + key, nil
}

//hyperf:weave ReadThrough rules
func (r *Reader) readThrough(ctx context.Context, key string) (string, error) {
	return r.ReadOne(ctx, key)
}

//hyperf:command catalog read
func Read(ctx context.Context, args []string, reader *Reader) (string, error) {
	if len(args) != 1 {
		return "", errors.New("expected one key")
	}
	return reader.ReadThrough(ctx, args[0])
}
