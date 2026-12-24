package di

import (
	"fmt"
	"reflect"
)

// Bind registers a nonempty interface I as an alias of a concrete service T.
// Get shares the target and its cleanup. Make constructs a fresh T using the
// target's original constructor. The target can be registered after the alias.
func Bind[I, T any](r *Registry) error {
	contract, target := reflect.TypeFor[I](), reflect.TypeFor[T]()
	if contract.Kind() != reflect.Interface || contract.NumMethod() == 0 || target.Kind() == reflect.Interface || !target.Implements(contract) {
		return fmt.Errorf("di: cannot bind %v to %v", target, contract)
	}
	return Provide(r, func(c *Container) (I, error) {
		var value T
		var err error
		if c.building != nil {
			value, err = Get[T](c)
		} else {
			value, err = Make[T](c)
		}
		if err != nil {
			var zero I
			return zero, err
		}
		return any(value).(I), nil
	})
}
