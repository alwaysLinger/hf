package aop

import "github.com/hyperf/hf/aop/runtime"

// Receiver returns the target method's receiver. T must be the exact
// receiver type or an interface it implements.
func Receiver[T any](p Point) T { return runtime.Receiver[T](p) }

// Arg reads a parameter by its constant declaration name. T must match the
// parameter type exactly. Use a slice for a variadic parameter.
func Arg[T any](p Point, name string) T { return runtime.Arg[T](p, name) }

// SetArg replaces a parameter for subsequent calls from this layer, including
// between retries. The same name and type constraints as Arg apply.
func SetArg[T any](p Point, name string, value T) { runtime.SetArg(p, name, value) }

// Result returns a business result and whether it was written in this round.
// The index defaults to zero. HF permits one non-negative integer constant
// within the business results, excluding a trailing error. T must match exactly.
func Result[T any](p Point, index ...int) (T, bool) {
	return runtime.Result[T](p, index)
}

// SetResult writes the zero-based business result at index. Keep the
// index before the value so calls with two integer arguments are unambiguous.
func SetResult[T any](p Point, index int, value T) {
	runtime.SetResult(p, value, []int{index})
}

// SetValue writes the first business result, including a zero value or nil.
func SetValue[T any](p Point, value T) {
	runtime.SetResult(p, value, nil)
}
