// Package validation checks the JSON representation of a decoded request.
// It has no dependency on an HTTP server, container or shared registry.
package validation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	ErrUnauthorized = errors.New("validation: unauthorized")
	ErrRules        = errors.New("validation: invalid rule definition")
	ErrInput        = errors.New("validation: expected an encodable JSON object")
)

// Errors holds stable rule codes. Order preserves first failure order for
// presentation. No request values or callback error messages are included.
type Errors struct {
	Fields map[string][]string `json:"errors"`
	Order  []string            `json:"-"`
}

func (*Errors) Error() string { return "validation failed" }

func (e *Errors) add(key, code string) {
	if prior, ok := e.Fields[key]; !ok {
		e.Order = append(e.Order, key)
	} else if slices.Contains(prior, code) {
		return
	}
	e.Fields[key] = append(e.Fields[key], code)
}

// Rule evaluates one normalized JSON value. A zero Rule is a configuration error.
type Rule struct {
	code     string
	check    func(subject) bool
	implicit bool
	stars    int
}

// Custom uses a public, constant error code. The check must not mutate input.
// Numbers reach the check as json.Number, including when the input was typed.
func Custom(code string, check func(any) bool) Rule {
	if check == nil {
		return Rule{}
	}
	return Rule{code: code, check: func(s subject) bool { return check(s.value) }}
}

func Required() Rule {
	return Rule{code: "required", implicit: true, check: func(s subject) bool { return filled(s.value) }}
}

func filled(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(x) != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
}

func String() Rule  { return Custom("string", func(v any) bool { _, ok := v.(string); return ok }) }
func Array() Rule   { return Custom("array", func(v any) bool { _, ok := v.([]any); return ok }) }
func Boolean() Rule { return Custom("boolean", func(v any) bool { _, ok := v.(bool); return ok }) }

// Integer accepts unquoted JSON numbers representable as base-10 int64.
func Integer() Rule {
	return Custom("integer", func(v any) bool {
		n, ok := v.(json.Number)
		if !ok {
			return false
		}
		_, err := n.Int64()
		return err == nil
	})
}

// Length checks an inclusive range, measured in Unicode code points or items.
func Length(min, max int) Rule {
	if min < 0 || max < min {
		return Rule{}
	}
	return Custom("length", func(v any) bool {
		var n int
		switch x := v.(type) {
		case string:
			n = utf8.RuneCountInString(x)
		case []any:
			n = len(x)
		default:
			return false
		}
		return n >= min && n <= max
	})
}

// Match uses Go regexp semantics. Anchor the pattern for a whole-string match.
func Match(pattern *regexp.Regexp) Rule {
	if pattern == nil {
		return Rule{}
	}
	return Custom("regex", func(v any) bool {
		s, ok := v.(string)
		return ok && pattern.MatchString(s)
	})
}

// Field uses dotted object keys, zero-based indices and * for array elements.
// Missing fields and nullable nulls run only presence and conditional presence
// rules. Failed presence checks and Bail stop further rules for this field.
type Field struct {
	Path     string
	Rules    []Rule
	Nullable bool
	Bail     bool
}

var validCode = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_-]*$")

func validPath(path string) bool {
	if path == "*" || strings.HasPrefix(path, "*.") {
		return false
	}
	for _, part := range strings.Split(path, ".") {
		if part == "" || (part != "*" && strings.Contains(part, "*")) {
			return false
		}
	}
	return true
}

func (f Field) valid() bool {
	if len(f.Rules) == 0 || !validPath(f.Path) {
		return false
	}
	stars := strings.Count(f.Path, "*")
	for _, rule := range f.Rules {
		if !validCode.MatchString(rule.code) || rule.check == nil || rule.stars > stars {
			return false
		}
	}
	return true
}

// visit expands wildcards only for actual array elements. The parent field
// must carry its own Required rule if an empty or absent array is invalid.
func (f Field) visit(out *Errors, rest string, s subject) {
	if rest == "" {
		for _, rule := range f.Rules {
			if !rule.implicit && (!s.present || (s.value == nil && f.Nullable)) {
				continue
			}
			if !rule.check(s) {
				out.add(s.path, rule.code)
				if f.Bail || rule.implicit {
					break
				}
			}
		}
		return
	}
	k, tail, _ := strings.Cut(rest, ".")
	prefix := s.path
	if prefix != "" {
		prefix += "."
	}
	if k == "*" {
		items, ok := s.value.([]any)
		if !ok && s.present {
			out.add(s.path, "array")
			return
		}
		for i, item := range items {
			index := strconv.Itoa(i)
			f.visit(out, tail, subject{
				root: s.root, path: prefix + index, value: item,
				present: true, indices: append(s.indices, index),
			})
		}
		return
	}
	s.path = prefix + k
	s.value, s.present = child(s.value, k)
	f.visit(out, tail, s)
}

func child(value any, k string) (next any, ok bool) {
	switch v := value.(type) {
	case map[string]any:
		next, ok = v[k]
	case []any:
		if i, err := strconv.Atoi(k); err == nil && i >= 0 && i < len(v) && strconv.Itoa(i) == k {
			next, ok = v[i], true
		}
	}
	return next, ok
}

// Validate applies fields in declaration order. Encoding honors JSON tags,
// including omitempty. Use a map for exact presence information after decoding.
func Validate(input any, fields ...Field) error {
	for i, f := range fields {
		if !f.valid() {
			return fmt.Errorf("%w at field %d", ErrRules, i)
		}
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return ErrInput
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var obj map[string]any
	if d.Decode(&obj) != nil || obj == nil {
		return ErrInput
	}
	out := &Errors{Fields: make(map[string][]string)}
	for _, f := range fields {
		f.visit(out, f.Path, subject{root: obj, value: obj, present: true})
	}
	if len(out.Order) != 0 {
		return out
	}
	return nil
}

// FormRequest applies an authorization policy before evaluating the supplied
// typed request. Omitted authorization denies access. For public forms use Allow.
type FormRequest[T any] struct {
	Authorize func(context.Context) (bool, error)
	Fields    []Field
}

func Allow(context.Context) (bool, error) { return true, nil }

func (f FormRequest[T]) Validate(ctx context.Context, input T) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.Authorize == nil {
		return ErrUnauthorized
	}
	ok, err := f.Authorize(ctx)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ok {
		return ErrUnauthorized
	}
	if err := Validate(input, f.Fields...); err != nil {
		return err
	}
	return ctx.Err()
}
