package di_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/huangdijia/hyperf-go/src/di"
)

func TestM17Resource(t *testing.T) {
	type pool struct{}
	type client struct{}
	failed, cleanup := errors.New("failed"), errors.New("cleanup")
	var log []string
	first := func(r *di.Registry) error {
		return di.ProvideResource(r, func(*di.Container) (*pool, func() error, error) {
			return new(pool), func() error { log = append(log, "pool"); return nil }, nil
		})
	}
	partial := func(r *di.Registry) error {
		return di.ProvideResource(r, func(c *di.Container) (*client, func() error, error) {
			if _, err := di.Get[*pool](c); err != nil {
				return nil, nil, err
			}
			return nil, func() error { log = append(log, "client"); return cleanup }, failed
		})
	}
	c, err := di.Build(first, partial)
	if c != nil || !errors.Is(err, failed) || !errors.Is(err, cleanup) || !slices.Equal(log, []string{"client", "pool"}) {
		t.Fatal(err, log)
	}
	log = nil
	c, err = di.Build(first)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := di.Make[*pool](c); v != nil || !errors.Is(err, di.ErrResourceScope) || len(log) != 1 {
		t.Fatal(err, log)
	}
	if _, err := di.Get[*pool](c); err != nil {
		t.Fatal(err)
	}
	if c.Close() != nil || c.Close() != nil || len(log) != 2 {
		t.Fatal(log)
	}
	t.Log("resource rollback, joined errors and transient cleanup verified")
}
