// Package stringable provides immutable operations on UTF-8 strings.
package stringable

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type Value string

func (v Value) String() string               { return string(v) }
func (v Value) Trim() Value                  { return Value(strings.TrimSpace(string(v))) }
func (v Value) Upper() Value                 { return Value(strings.ToUpper(string(v))) }
func (v Value) Lower() Value                 { return Value(strings.ToLower(string(v))) }
func (v Value) Length() int                  { return utf8.RuneCountInString(string(v)) }
func (v Value) Append(parts ...string) Value { return v + Value(strings.Join(parts, "")) }
func (v Value) Contains(part string) bool    { return part != "" && strings.Contains(string(v), part) }
func (v Value) Replace(search, replace string) Value {
	if search == "" {
		return v
	}
	return Value(strings.ReplaceAll(string(v), search, replace))
}
func (v Value) Before(part string) Value {
	if part == "" {
		return v
	}
	s, _, _ := strings.Cut(string(v), part)
	return Value(s)
}
func (v Value) After(part string) Value {
	if _, s, ok := strings.Cut(string(v), part); ok {
		return Value(s)
	}
	return v
}

// Substr uses code point offsets. Negative start counts from the end,
// and a negative length excludes that many trailing code points.
func (v Value) Substr(start, length int) Value {
	s := []rune(v)
	if start < 0 {
		start = max(0, len(s)+start)
	}
	start = min(len(s), start)
	if length < 0 {
		length = max(0, len(s)-start+length)
	}
	return Value(s[start : start+min(length, len(s)-start)])
}

// Studly uppercases the first rune in each space-, dash- or underscore-separated word.
func (v Value) Studly() Value {
	var out strings.Builder
	first := true
	for _, r := range v {
		if unicode.IsSpace(r) || r == '-' || r == '_' {
			first = true
			continue
		}
		if first {
			r = unicode.ToUpper(r)
			first = false
		}
		out.WriteRune(r)
	}
	return Value(out.String())
}
func (v Value) Camel() Value {
	s := []rune(v.Studly())
	if len(s) > 0 {
		s[0] = unicode.ToLower(s[0])
	}
	return Value(s)
}
