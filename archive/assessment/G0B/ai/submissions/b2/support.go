package feature

import (
	"context"
	"errors"
)

var ErrBusy = errors.New("busy")

type StoreFunc func(context.Context, string, string) (bool, error)

func (f StoreFunc) Save(c context.Context, op, id string) (bool, error) { return f(c, op, id) }
