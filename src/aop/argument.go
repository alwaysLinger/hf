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

func Output[T any](index int, ptr *T) Slot { return Slot{index: index, ptr: ptr} }

// A layer usually binds one or two values. Scan those slots instead of
// allocating a map of every target parameter on every call.
func (c *call) slot(name string, index int) *Slot {
	for i := range c.slots {
		s := &c.slots[i]
		if s.name == name && s.index == index {
			return s
		}
	}
	return nil
}

// Check the pointer to the declared type. A nil *User stored in a **User
// slot is a valid value, and is distinct from an absent slot.
func address[T any](s *Slot) *T {
	if s == nil {
		return nil
	}
	ptr, _ := s.ptr.(*T)
	return ptr
}

// Arg reads a named parameter. The weaver checks the constant name and T.
func Arg[T any](p Point, name string) (T, bool) {
	if p.live() && name != "" {
		if ptr := address[T](p.c.slot(name, -1)); ptr != nil {
			return *ptr, true
		}
	}
	var zero T
	return zero, false
}

// SetArg replaces a parameter before Proceed starts.
func SetArg[T any](p Point, name string, value T) error {
	if !p.live() {
		return ErrExpired
	}
	if p.c.gate.used.Load() {
		return ErrStarted
	}
	ptr := address[T](p.c.slot(name, -1))
	if name == "" || ptr == nil {
		return fmt.Errorf("%w: input %q", ErrBinding, name)
	}
	*ptr = value
	return nil
}

// Result reads a business result after delegation or a successful SetResult.
func Result[T any](p Point, index int) (T, bool) {
	if p.live() && index >= 0 && index < len(p.c.written) && p.c.written[index] {
		if ptr := address[T](p.c.slot("", index)); ptr != nil {
			return *ptr, true
		}
	}
	var zero T
	return zero, false
}

// SetResult replaces one business result. The trailing error is never a slot.
func SetResult[T any](p Point, index int, value T) error {
	if !p.live() {
		return ErrExpired
	}
	ptr := address[T](p.c.slot("", index))
	if index < 0 || index >= len(p.c.written) || ptr == nil {
		return fmt.Errorf("%w: result %d", ErrBinding, index)
	}
	*ptr = value
	p.c.written[index] = true
	return nil
}
