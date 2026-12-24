// Package invocation defines a single request, command, RPC call or job
// attempt. Each boundary owns an independent contextx store and DI scope.
package invocation

import (
	"context"
	"errors"

	"github.com/huangdijia/hyperf-go/src/contextx"
	"github.com/huangdijia/hyperf-go/src/di"
)

// Kind identifies the boundary that owns the current invocation.
type Kind string

const (
	HTTP    Kind = "http"
	Command Kind = "command"
	RPC     Kind = "rpc"
	Job     Kind = "job"
)

// Info names the handler, never its arguments. For HTTP, Name is the method,
// not a request URL. Treat names as untrusted when logging or labeling metrics.
type Info struct {
	Kind Kind
	Name string
}

type key struct{}

// Current returns a copy of the innermost invocation's metadata. Its presence
// does not guarantee the context is still usable. Check ctx.Err separately.
func Current(ctx context.Context) (Info, bool) {
	if ctx == nil {
		return Info{}, false
	}
	info, ok := ctx.Value(key{}).(Info)
	return info, ok
}

// Begin creates a child invocation, preserving ordinary Go context values,
// deadlines and cancellation. Always close the returned scope after its users
// have drained. Use Begin for endpoints with protocol-specific cleanup rules.
func Begin(parent context.Context, kind Kind, name string) (context.Context, *di.Scope) {
	ctx := context.WithValue(parent, key{}, Info{Kind: kind, Name: name})
	return di.WithScope(contextx.New(ctx))
}

// Run closes the scope on return or panic. It joins cleanup errors with the
// callback error and allows a panic to propagate to the caller. The callback
// must honor cancellation and must not return values that require a live scope.
func Run[T any](parent context.Context, kind Kind, name string, fn func(context.Context) (T, error)) (result T, err error) {
	if parent == nil || fn == nil {
		return result, errors.New("invocation: context and callback required")
	}
	ctx, scope := Begin(parent, kind, name)
	defer func() {
		if closeErr := scope.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	return fn(ctx)
}
