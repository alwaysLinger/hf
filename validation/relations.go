package validation

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
)

// A subject belongs to this validation only. Reusable rules capture schema
// information, never the request data or the current wildcard bindings.
type subject struct {
	root    map[string]any
	path    string
	value   any
	present bool
	indices []string
}

func (s subject) peer(path string) (any, bool) {
	var cur any = s.root
	indices := s.indices
	for k := range strings.SplitSeq(path, ".") {
		if k == "*" {
			k, indices = indices[0], indices[1:] // cardinality checked by Field.valid
		}
		var ok bool
		cur, ok = child(cur, k)
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

// Present requires a key, even when its value is null.
func Present() Rule {
	return Rule{code: "present", implicit: true, check: func(s subject) bool { return s.present }}
}

// Missing forbids the field, including explicit null and zero values.
func Missing() Rule {
	return Rule{code: "missing", implicit: true, check: func(s subject) bool { return !s.present }}
}

// Filled checks Required only when the key exists.
func Filled() Rule {
	return Rule{code: "filled", implicit: true, check: func(s subject) bool { return !s.present || filled(s.value) }}
}

func dependent(code string, implicit bool, paths []string, check func(subject, []string) bool) Rule {
	if len(paths) == 0 {
		return Rule{}
	}
	paths = slices.Clone(paths)
	stars := 0
	for _, path := range paths {
		if !validPath(path) {
			return Rule{}
		}
		stars = max(stars, strings.Count(path, "*"))
	}
	return Rule{code: code, implicit: implicit, stars: stars, check: func(s subject) bool { return check(s, paths) }}
}

// Same requires a matching field of the same JSON type and value. Peer paths
// start at the root and bind wildcards in the target field's index order.
func Same(other string) Rule {
	return dependent("same", false, []string{other}, func(s subject, paths []string) bool {
		v, ok := s.peer(paths[0])
		return ok && reflect.DeepEqual(s.value, v)
	})
}

// Different requires all referenced fields to exist and each to differ from this value.
func Different(others ...string) Rule {
	return dependent("different", false, others, func(s subject, paths []string) bool {
		for _, p := range paths {
			if v, ok := s.peer(p); !ok || reflect.DeepEqual(s.value, v) {
				return false
			}
		}
		return true
	})
}

// Confirmed requires an equal value at the resolved path plus "_confirmation".
func Confirmed() Rule {
	return Rule{code: "confirmed", check: func(s subject) bool {
		v, ok := s.peer(s.path + "_confirmation")
		return ok && reflect.DeepEqual(s.value, v)
	}}
}

func condition(code, other string, values []any, negate bool) Rule {
	if len(values) == 0 {
		return Rule{}
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return Rule{}
	}
	var expected []any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err = d.Decode(&expected); err != nil {
		return Rule{}
	}
	for _, v := range expected {
		switch v.(type) {
		case nil, string, bool, json.Number:
		default:
			return Rule{}
		}
	}
	return dependent(code, true, []string{other}, func(s subject, paths []string) bool {
		v, exists := s.peer(paths[0])
		matched := exists && slices.Contains(expected, v)
		return matched == negate || filled(s.value)
	})
}

// RequiredIf requires a filled value if the other field equals one of the
// supplied JSON scalars. No loose conversion is performed. Missing differs from null.
func RequiredIf(other string, values ...any) Rule {
	return condition("required_if", other, values, false)
}

// RequiredUnless requires a filled value unless the other field exists and
// matches one of the supplied JSON scalars.
func RequiredUnless(other string, values ...any) Rule {
	return condition("required_unless", other, values, true)
}

func presence(code string, others []string, with, all bool) Rule {
	return dependent(code, true, others, func(s subject, paths []string) bool {
		if filled(s.value) {
			return true
		}
		matches := func(path string) bool {
			v, _ := s.peer(path)
			return filled(v) == with
		}
		// The target is empty. For "all", any non-match exempts it.
		// For "any", even one match makes it required.
		if all {
			return slices.ContainsFunc(paths, func(path string) bool { return !matches(path) })
		}
		return !slices.ContainsFunc(paths, matches)
	})
}

// RequiredWith requires a filled value if any peer is filled.
func RequiredWith(others ...string) Rule { return presence("required_with", others, true, false) }

// RequiredWithAll requires a filled value if every peer is filled.
func RequiredWithAll(others ...string) Rule { return presence("required_with_all", others, true, true) }

// RequiredWithout requires a filled value if any peer is missing or empty.
func RequiredWithout(others ...string) Rule {
	return presence("required_without", others, false, false)
}

// RequiredWithoutAll requires a filled value if every peer is missing or empty.
func RequiredWithoutAll(others ...string) Rule {
	return presence("required_without_all", others, false, true)
}
