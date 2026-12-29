package adapter

import (
	"context"
	"net/http"
	"testing"

	"g0e.local/core"
)

// web.WrapHandler returns a streaming response. The post-hook runs before
// the stream. The caller context shim also discards route-added values.
func TestHTTPBoundary(t *testing.T) {
	boundary(t, bind, "before,after,action:first:unmarked,before,after,action:second:unmarked,action:third:unmarked")
}

// Remove only the caller context shim. Marks survive but ordering is unchanged.
// No cancellation or timeout assertions are made for this control.
func TestNativeContext(t *testing.T) {
	native := func(a *core.App, begin func(context.Context) (context.Context, func())) http.Handler {
		return route(a, begin, func(f core.Action) http.Handler { return core.HTTP(f) })
	}
	boundary(t, native, "before,after,action:first:marked,before,after,action:second:marked,action:third:unmarked")
}

// Wrapping the kernel observes execution before and after the HTTP action.
func TestOuterHTTP(t *testing.T) {
	outer := func(a *core.App, begin func(context.Context) (context.Context, func())) http.Handler {
		serve := Bind(a)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, end := begin(r.Context())
			defer end()
			serve.ServeHTTP(w, r.WithContext(c))
		})
	}
	boundary(t, outer, "before,action:first:marked,after,before,action:second:marked,after,action:third:unmarked")
}
