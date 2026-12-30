// Package sqlparam resolves SQL parameters consistently across database and ORM.
package sqlparam

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
)

// Resolve nullable key and predicate parameters before choosing SQL. Bind
// the resolved value so the driver cannot evaluate a stateful Valuer again.
// MySQL also accepts unsigned 64-bit values above math.MaxInt64.
func Resolve(v any) (any, error) {
	seen := map[any]bool{}
	for v != nil {
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Pointer && rv.IsNil() {
			return nil, nil
		}
		if valuer, ok := v.(driver.Valuer); ok {
			result, err := valuer.Value()
			if err != nil {
				return nil, fmt.Errorf("database: value conversion: %w", err)
			}
			if _, unsigned := result.(uint64); !unsigned && !driver.IsValue(result) {
				return nil, fmt.Errorf("database: invalid driver value %T", result)
			}
			if b, ok := result.([]byte); ok && b == nil {
				return nil, nil
			}
			return result, nil
		}
		if rv.Kind() != reflect.Pointer {
			if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 && rv.IsNil() {
				return nil, nil
			}
			break
		}
		if seen[v] {
			return nil, errors.New("database: cyclic parameter")
		}
		seen[v] = true
		v = rv.Elem().Interface()
	}
	return v, nil
}
