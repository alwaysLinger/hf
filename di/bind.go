package di

import (
	"fmt"
	"reflect"
)

// Bind registers a nonempty interface I as an alias of a concrete service T.
// Get shares the target and its cleanup. Make constructs a fresh T using the
// target's original constructor. The target can be registered after the alias.
func Bind[I, T any](r *Registry) error {
	return bind[I, T](r, true)
}

// BindSeparate uses T's constructor under an independent interface key.
// Build runs the constructor once per registered key, including T itself.
// Dependencies resolved with Get remain shared. Register cleanups for every
// acquisition, or use Bind instead if both keys must share one resource.
func BindSeparate[I, T any](r *Registry) error {
	return bind[I, T](r, false)
}

func bind[I, T any](r *Registry, share bool) error {
	contract, target := reflect.TypeFor[I](), reflect.TypeFor[T]()
	if contract.Kind() != reflect.Interface || contract.NumMethod() == 0 || target.Kind() == reflect.Interface || !target.Implements(contract) {
		return fmt.Errorf("di: cannot bind %v to %v", target, contract)
	}
	return Provide(r, func(c *Container) (I, error) {
		create := construct[T]
		if share && c.building != nil {
			create = Get[T]
		}
		value, err := create(c)
		if err != nil {
			var zero I
			return zero, err
		}
		return any(value).(I), nil
	})
}
