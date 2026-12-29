package aop

import "fmt"

// Slot binds an inferred parameter name or result position to Go storage.
// Input and Output are used by generated code. Advice uses Arg and Result.
type Slot struct {
	name  string
	index int
	ptr   any
}

func Input[T any](name string, ptr *T) Slot { return Slot{name: name, index: -1, ptr: ptr} }

// Output keeps the result pointer in its own slot. This extra indirection
// lets Go return a slice from Result without moving the surrounding advice
// state to the heap. See BenchmarkTargets/MultipleResults.
func Output[T any](index int, ptr *T) Slot { return Slot{index: index, ptr: &ptr} }

// A layer usually binds one or two values. Scan those slots instead of
// allocating a map of every target parameter on every call.
func (c *Invocation) slot(name string, index int) *Slot {
	for i := range c.slots {
		s := &c.slots[i]
		if s.name == name && s.index == index {
			return s
		}
	}
	return nil
}

// Check the storage type, not its contents. A typed nil is a valid value.
func address[T any](s *Slot) *T {
	if s == nil {
		return nil
	}
	ptr, _ := s.ptr.(*T)
	return ptr
}

func resultAddress[T any](s *Slot) *T {
	if pp := address[*T](s); pp != nil {
		return *pp
	}
	return nil
}

// Arg reads a named parameter. The weaver checks the constant name and T.
func Arg[T any, P anyPoint](point P, name string) (T, bool) {
	p := pointOf(point)
	if p.live() && name != "" {
		if ptr := address[T](p.c.slot(name, -1)); ptr != nil {
			return *ptr, true
		}
	}
	var zero T
	return zero, false
}

// SetArg replaces a parameter before Proceed starts.
func SetArg[T any, P BeforePoint | Point](point P, name string, value T) error {
	p := pointOf(point)
	if !p.live() {
		return ErrExpired
	}
	if p.c.delegation.Load() != notStarted {
		return ErrStarted
	}
	ptr := address[T](p.c.slot(name, -1))
	if name == "" || ptr == nil {
		return fmt.Errorf("%w: input %q", ErrBinding, name)
	}
	*ptr = value
	return nil
}

func (c *Invocation) hasResult(index int) bool {
	return index >= 0 && index < len(c.written) && c.written[index]
}

// Result reads a business result after delegation or a successful SetResult.
func Result[T any, P AfterPoint | Point](point P, index int) (T, bool) {
	p := pointOf(point)
	if p.live() && p.c.hasResult(index) {
		if ptr := resultAddress[T](p.c.slot("", index)); ptr != nil {
			return *ptr, true
		}
	}
	var zero T
	return zero, false
}

// SetResult replaces one business result. Only Around can supply a missing
// result. The trailing error is never a slot.
func SetResult[T any, P AfterPoint | Point](point P, index int, value T) error {
	p := pointOf(point)
	if !p.live() {
		return ErrExpired
	}
	ptr := resultAddress[T](p.c.slot("", index))
	if _, after := any(point).(AfterPoint); after && ptr != nil && !p.c.hasResult(index) {
		return ErrMissingResult
	}
	if index < 0 || index >= len(p.c.written) || ptr == nil {
		return fmt.Errorf("%w: result %d", ErrBinding, index)
	}
	*ptr = value
	p.c.written[index] = true
	return nil
}

// Value reads the single business result.
func Value[T any, P AfterPoint | Point](p P) (T, bool) { return Result[T](p, 0) }

// SetValue writes the single business result.
func SetValue[T any, P AfterPoint | Point](p P, value T) error { return SetResult(p, 0, value) }

// Error returns the most recent downstream or explicitly set error.
func Error[P AfterPoint | Point](p P) error {
	state := pointOf(p).state()
	if state == nil {
		return ErrExpired
	}
	return state.pendingErr
}

// SetError overrides the pending error. A non-nil advice return takes precedence.
func SetError(p Point, err error) error {
	state := p.state()
	if state == nil {
		return ErrExpired
	}
	state.pendingErr = err
	state.override = true
	return nil
}

// ClearError clears the pending error without marking missing results complete.
func ClearError(p Point) error { return SetError(p, nil) }

// Return supplies the single result and trailing error without calling Proceed.
func Return[T any](p Point, value T, err error) error {
	if e := SetValue(p, value); e != nil {
		return e
	}
	return SetError(p, err)
}
