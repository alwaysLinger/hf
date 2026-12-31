// Package configpath defines the dotted path syntax shared by profile files
// and component providers. Each caller decides which names it may mount.
package configpath

import (
	"errors"
	"regexp"
	"strings"
)

const MaxDepth = 32

var (
	ErrTooDeep        = errors.New("configuration path exceeds maximum depth")
	errInvalidSegment = errors.New("invalid configuration path segment")
	segment           = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
)

// ValidSegment accepts a single key. One underscore joins words. Two
// underscores are reserved for separators in environment overrides.
func ValidSegment(key string) bool { return segment.MatchString(key) }

// Parse checks depth before syntax. Except for ErrTooDeep it returns all
// segments even on error, so a caller can diagnose a reserved root first.
func Parse(path string) ([]string, error) {
	if strings.Count(path, ".") >= MaxDepth {
		return nil, ErrTooDeep
	}
	parts := strings.Split(path, ".")
	for _, part := range parts {
		if !ValidSegment(part) {
			return parts, errInvalidSegment
		}
	}
	return parts, nil
}

// Nest places values under a previously validated, nonempty mount path.
// It wraps the map without copying its contents.
func Nest(path string, values map[string]any) map[string]any {
	parts := strings.Split(path, ".")
	for i := len(parts) - 1; i >= 0; i-- {
		values = map[string]any{parts[i]: values}
	}
	return values
}
