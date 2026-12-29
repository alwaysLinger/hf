package aop

// Lazy holds a deferred option value of type T. Advice accepting Lazy[T]
// controls inside its own body when (or whether) to compute the value via Get.
type Lazy[T any] struct {
	fn  func() T
	val T
}

// LazyOf wraps a provider function into a Lazy[T].
func LazyOf[T any](fn func() T) Lazy[T] { return Lazy[T]{fn: fn} }

// LazyValue wraps a constant value into a Lazy[T] without allocating a closure.
func LazyValue[T any](v T) Lazy[T] { return Lazy[T]{val: v} }

// Get returns the option value. When backed by a provider function, each call
// invokes the provider without memoization.
func (l Lazy[T]) Get() T {
	if l.fn != nil {
		return l.fn()
	}
	return l.val
}
