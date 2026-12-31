package transaction

import (
	"errors"
	"reflect"
	"slices"
)

// Importing go-sql-driver/mysql would register it even in SQLite-only apps.
// Its error exposes the code as a field, not a method. Inspect only failed
// statements, require the exact driver declaration and field type, and never
// infer transaction loss from text, SQLSTATE or another driver's code.
func mysqlDeadlock(err error) bool {
	for err != nil {
		v := reflect.ValueOf(err)
		if v.Kind() == reflect.Pointer && !v.IsNil() {
			elem := v.Elem()
			typ := elem.Type()
			if elem.Kind() == reflect.Struct && typ.PkgPath() == "github.com/go-sql-driver/mysql" && typ.Name() == "MySQLError" {
				number := elem.FieldByName("Number")
				return number.IsValid() && number.Type() == reflect.TypeFor[uint16]() && number.Uint() == 1213
			}
		}
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			return slices.ContainsFunc(joined.Unwrap(), mysqlDeadlock)
		}
		err = errors.Unwrap(err)
	}
	return false
}
