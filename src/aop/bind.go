package aop

// Binding and Hook are compile-time markers. They carry no runtime state.
type Binding struct{}
type Hook struct{}

// Bind associates a local function, method expression or Match with its hooks.
// Declare it at package scope as var _ = aop.Bind((*Service).Find, ...).
// Targets are not required to accept context.Context unless a hook requires it.
// The weaver validates the function signatures. No registry or init is needed.
func Bind[T any](target T, hooks ...Hook) Binding { return Binding{} }

// BindWithContext behaves like Bind and additionally requires every selected
// target to accept context.Context as its first parameter.
func BindWithContext[T any](target T, hooks ...Hook) Binding { return Binding{} }

// Match selects local declarations by name, e.g. Match("*Service.Get*", "Load*").
// Use it directly as the target of Bind or BindWithContext. Every constant pattern must match.
func Match(patterns ...string) Binding { return Binding{} }

// Before invokes fn before the next layer. Higher priorities enter first.
func Before[F any](fn F, priority ...int) Hook { return Hook{} }

// Around invokes typed or Point advice. The optional priority defaults to 0.
func Around[F any](fn F, priority ...int) Hook { return Hook{} }

// With supplies a named constant to a Before or Around parameter. The weaver
// checks each value against the corresponding Go parameter before generation.
func (Hook) With(name string, value any) Hook { return Hook{} }

// WithFunc supplies a zero-argument provider for a named Before or Around
// parameter. When the advice parameter has type T, the provider is invoked
// as the advice layer runs; when it has type Lazy[T] or func() T, the provider
// is passed into the advice for on-demand evaluation.
func (Hook) WithFunc(name string, fn any) Hook { return Hook{} }

// WithMetaFunc supplies a Meta-aware provider for a named Before or Around
// parameter. When the advice parameter has type T, the provider is invoked
// with the target's Meta as the advice layer runs; when it has type Lazy[T],
// func() T, or func(Meta) T, it is passed into the advice for on-demand evaluation.
func (Hook) WithMetaFunc(name string, fn any) Hook { return Hook{} }

// Exclude removes targets only from the immediately preceding Match.
func (Binding) Exclude(patterns ...string) Binding { return Binding{} }

// Require fails at package initialization unless the compiler has validated
// and woven this binding. Use var _ = aop.Require(aop.Bind(...)).
func Require(binding Binding) Binding {
	panic("aop: required binding was not woven; use hf go or hf build")
}
