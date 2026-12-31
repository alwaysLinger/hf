package config

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hyperf/hf/internal/configpath"
)

// ErrInvalidOptions identifies all failures returned by Decode.
var ErrInvalidOptions = errors.New("config: invalid options")

// OptionsError reports only the declared path and a fixed diagnostic.
// Unknown input keys and the text of validation errors are never included.
type OptionsError struct {
	Path   string
	Reason string
	cause  error
}

func (e *OptionsError) Error() string {
	if e.Path == "" {
		return ErrInvalidOptions.Error() + ": " + e.Reason
	}
	return ErrInvalidOptions.Error() + " at " + e.Path + ": " + e.Reason
}

// GoString keeps the private validation cause out of diagnostic dumps.
func (e *OptionsError) GoString() string { return e.Error() }

// Is matches validation sentinels without exposing the original error via Unwrap.
func (e *OptionsError) Is(target error) bool {
	return target == ErrInvalidOptions || errors.Is(e.cause, target)
}

// Decode reads one snapshot below a declared dotted path. T must be a struct
// with unique, required config:"snake_case" fields. Objects are closed: all
// their keys must be declared. After decoding, an optional Validate() error
// method on *T runs once. A failed call never returns partial options.
func Decode[T any](r *Repository, path string) (options *T, err error) {
	for part := range strings.SplitSeq(path, ".") {
		if !configpath.ValidSegment(part) {
			return nil, &OptionsError{Reason: "invalid path"}
		}
	}
	if r == nil {
		return nil, &OptionsError{Path: path, Reason: "missing repository"}
	}
	out := new(T)
	dst := reflect.ValueOf(out).Elem()
	if dst.Kind() != reflect.Struct {
		return nil, &OptionsError{Path: path, Reason: "expected a struct type"}
	}
	if err := decodeObject(dst, r.Get(path, nil), path); err != nil {
		return nil, err
	}
	if validator, ok := any(out).(interface{ Validate() error }); ok {
		if err := validateOptions(path, validator.Validate); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func validateOptions(path string, validate func() error) (err error) {
	defer func() {
		if recover() != nil {
			err = &OptionsError{Path: path, Reason: "validation panicked"}
		}
	}()
	if cause := validate(); cause != nil {
		return &OptionsError{Path: path, Reason: "validation failed", cause: cause}
	}
	return nil
}

func decodeObject(dst reflect.Value, raw any, path string) error {
	obj, ok := raw.(map[string]any)
	if !ok || obj == nil {
		return &OptionsError{Path: path, Reason: "expected an object"}
	}
	seen := make(map[string]bool, dst.NumField())
	for i := range dst.NumField() {
		field := dst.Type().Field(i)
		key := field.Tag.Get("config")
		if !field.IsExported() || field.Anonymous || !configpath.ValidSegment(key) || seen[key] {
			return &OptionsError{Path: path, Reason: "expected exported fields with unique config tags"}
		}
		seen[key] = true
		child := path + "." + key
		input, exists := obj[key]
		if !exists {
			return &OptionsError{Path: child, Reason: "missing field"}
		}
		if dst.Field(i).Kind() == reflect.Struct {
			if err := decodeObject(dst.Field(i), input, child); err != nil {
				return err
			}
		} else if !setScalar(dst.Field(i), input) {
			return &OptionsError{Path: child, Reason: "invalid type or value out of range"}
		}
	}
	if len(seen) != len(obj) {
		return &OptionsError{Path: path, Reason: "unknown field"}
	}
	return nil
}

func setScalar(dst reflect.Value, raw any) bool {
	if dst.Type() == reflect.TypeFor[time.Duration]() {
		switch v := raw.(type) {
		case time.Duration:
			dst.SetInt(int64(v))
		case string:
			d, err := time.ParseDuration(v)
			if err != nil {
				return false
			}
			dst.SetInt(int64(d))
		default:
			return false
		}
		return true
	}
	if _, duration := raw.(time.Duration); duration {
		return false
	}
	src := reflect.ValueOf(raw)
	switch src.Kind() {
	case reflect.String:
		if dst.Kind() != reflect.String || !utf8.ValidString(src.String()) {
			return false
		}
		dst.SetString(src.String())
	case reflect.Bool:
		if dst.Kind() != reflect.Bool {
			return false
		}
		dst.SetBool(src.Bool())
	case reflect.Float32, reflect.Float64:
		f := src.Float()
		if !dst.CanFloat() || math.IsNaN(f) || math.IsInf(f, 0) || dst.OverflowFloat(f) {
			return false
		}
		dst.SetFloat(f)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n := src.Int()
		switch {
		case dst.CanInt() && !dst.OverflowInt(n):
			dst.SetInt(n)
		case dst.CanUint() && dst.Kind() != reflect.Uintptr && n >= 0 && !dst.OverflowUint(uint64(n)):
			dst.SetUint(uint64(n))
		default:
			return false
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n := src.Uint()
		switch {
		case dst.CanUint() && dst.Kind() != reflect.Uintptr && !dst.OverflowUint(n):
			dst.SetUint(n)
		case dst.CanInt() && n <= math.MaxInt64 && !dst.OverflowInt(int64(n)):
			dst.SetInt(int64(n))
		default:
			return false
		}
	default:
		return false
	}
	return true
}
