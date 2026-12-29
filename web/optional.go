package web

import "reflect"

// Optional records whether a JSON field was supplied to [Bind]. The optional
// bind tag controls whether the key may be omitted. T must be a string, bool,
// integer or a single pointer to one of those types. Only pointers accept null.
// Use Optional in request structs, not as a JSON response or database field.
type Optional[T any] struct {
	value   T
	present bool
}

// Get returns the bound value and whether its key was present. For Optional[*T],
// an explicit null returns (nil, true) and an omitted key returns (nil, false).
func (o Optional[T]) Get() (T, bool) {
	return o.value, o.present
}

type optionalField interface {
	bindTarget() reflect.Value
}

// Bind only calls bindTarget for keys it found and discards the entire DTO on
// error. Address the private value here so the usual scalar decoder can set it.
func (o *Optional[T]) bindTarget() reflect.Value {
	o.present = true
	return reflect.ValueOf(&o.value).Elem()
}

func optionalElement(t reflect.Type) (reflect.Type, bool) {
	// A struct embedding Optional also promotes bindTarget. Require the
	// wrapper's own private field, never a promoted field or method alone.
	f, ok := t.FieldByName("value")
	if !ok || len(f.Index) != 1 || f.PkgPath != reflect.TypeFor[Optional[bool]]().PkgPath() ||
		!reflect.PointerTo(t).Implements(reflect.TypeFor[optionalField]()) {
		return nil, false
	}
	elem := f.Type
	if elem.Kind() == reflect.Pointer {
		elem = elem.Elem()
	}
	return elem, true
}
