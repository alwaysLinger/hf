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
type Lifetime time.Duration

var cached = aop.Annotate[Lifetime](aop.Around(remember))
var _ = aop.Require(aop.BindWithContext(Title, cached.With(Lifetime(time.Minute))))

func Title(ctx context.Context, c Catalog, tenant, sku string) ([]byte, error) {
	return c.Load(ctx, tenant, sku)
}

func remember(ctx context.Context, c Catalog, tenant, sku string, ttl Lifetime, next func(context.Context) ([]byte, error)) ([]byte, error) {
	return c.Store.Remember(ctx, titleKey(tenant, sku), time.Duration(ttl), next)
}
