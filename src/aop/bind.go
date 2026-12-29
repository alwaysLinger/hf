package aop

// Binding and Hook are compile-time markers. They carry no runtime state.
type Binding struct{}
type Hook struct{}

// Bind associates a local function, method expression or Match with its hooks.
// Declare it at package scope as var _ = aop.Bind((*Service).Find, ...).
// An instantiated target selects exactly its Go type arguments. Match selects the declaration.
// Targets are not required to accept context.Context unless a hook requires it.
// The weaver validates the function signatures. No registry or init is needed.
func Bind[T any](target T, hooks ...Hook) Binding { return Binding{} }

// BindWithContext behaves like Bind and additionally requires every selected
// target to accept context.Context as its first parameter.
func BindWithContext[T any](target T, hooks ...Hook) Binding { return Binding{} }

// Match selects local declarations by name, e.g. Match("*Service.Get*", "Load*").
// Use it directly as the target of Bind or BindWithContext. Every constant pattern must match.
func Match(patterns ...string) Binding { return Binding{} }

// Before invokes typed or BeforePoint advice before the next layer.
// Higher priorities enter first. A non-nil guard error stops the call.
func Before[F any](fn F, priority ...int) Hook { return Hook{} }

// After schedules fn once its layer is reached. Arguments are read on exit.
// Hooks run in reverse entry order, including on a downstream error or panic.
// The function must return nothing. AfterPoint can replace existing business
// results. Use Around to change an error or supply missing results.
func After[F any](fn F, priority ...int) Hook { return Hook{} }

// Around wraps a target with Point advice. Each synchronous Proceed or
// ProceedContext runs the downstream chain again, including its side effects.
func Around[F any](fn F, priority ...int) Hook { return Hook{} }

// Use binds the Before, Around and After methods of a concrete instance.
// Each accepts context.Context and its corresponding point (BeforePoint,
// Point or AfterPoint). Before and Around may return error. After runs once
// on exit, including rejection by Before or a panic. Use a pointer to share
// state, and synchronize any mutations across concurrent calls.
func Use[T any](instance T, priority ...int) Hook { return Hook{} }

// With supplies a named constant to a hook parameter. The weaver
// checks each value against the corresponding Go parameter before generation.
func (Hook) With(name string, value any) Hook { return Hook{} }

// WithFunc supplies a zero-argument provider for a named hook parameter.
// For a parameter T, the provider runs when the hook is called. Lazy[T] and
// func() T receive the provider for on-demand evaluation.
func (Hook) WithFunc(name string, fn any) Hook { return Hook{} }

// WithMetaFunc supplies a Meta-aware provider for a named hook parameter.
// For a parameter T, the provider receives the target's Meta at hook invocation.
// Lazy[T], func() T and func(Meta) T allow on-demand evaluation.
func (Hook) WithMetaFunc(name string, fn any) Hook { return Hook{} }

// Exclude removes targets only from the immediately preceding Match.
func (Binding) Exclude(patterns ...string) Binding { return Binding{} }

// Require fails at package initialization unless the compiler has validated
// and woven this binding. Use var _ = aop.Require(aop.Bind(...)).
func Require(binding Binding) Binding {
	panic("aop: required binding was not woven; use hf go or hf build")
}
