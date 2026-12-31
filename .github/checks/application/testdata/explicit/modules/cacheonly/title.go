// Package cacheonly compares two ways to cache a public, read-only title.
package cacheonly

import (
	"context"
	"fmt"
	"time"

	"github.com/hyperf/hf/aop"
	"github.com/hyperf/hf/cache"
)

type Catalog struct {
	Store *cache.Store
	Load  func(context.Context, string, string) ([]byte, error)
}

func titleKey(tenant, sku string) string {
	return fmt.Sprintf("title:v1:%q:%q", tenant, sku)
}

// Invalidate after a successful write, once the transaction has committed.
func (c Catalog) Invalidate(ctx context.Context, tenant, sku string) error {
	return c.Store.Delete(ctx, titleKey(tenant, sku))
}

func ExplicitTitle(ctx context.Context, c Catalog, tenant, sku string) ([]byte, error) {
	return c.Store.Remember(ctx, titleKey(tenant, sku), time.Minute, func(ctx context.Context) ([]byte, error) {
		return c.Load(ctx, tenant, sku)
	})
}

// Only Title opts in. Require prevents an ordinary build silently bypassing the cache.
type Lifetime struct {
	TTL time.Duration
}

var _ = aop.OnAnnotation[Lifetime](
	aop.Func(remember),
	aop.WithRequireContext(),
	aop.WithRequireError(),
)
var _ = aop.Require(aop.Weave(Title, aop.WithAnnotation(Lifetime{TTL: time.Minute})))

func Title(ctx context.Context, c Catalog, tenant, sku string) ([]byte, error) {
	return c.Load(ctx, tenant, sku)
}

func remember(ctx context.Context, p aop.Point) error {
	ttl, _ := aop.Annotation[Lifetime](p)
	c := aop.Arg[Catalog](p, "c")
	tenant := aop.Arg[string](p, "tenant")
	sku := aop.Arg[string](p, "sku")
	val, err := c.Store.Remember(ctx, titleKey(tenant, sku), ttl.TTL, func(ctx context.Context) ([]byte, error) {
		if err := p.ProceedContext(ctx); err != nil {
			return nil, err
		}
		got, _ := aop.Result[[]byte](p)
		return got, nil
	})
	aop.SetResult(p, val)
	return err
}
