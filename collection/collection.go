// Package collection provides eager, typed operations on slices. Results
// use new containers with shallow copies of elements. List operations return
// non-nil dense slices even for empty input. Callbacks must not mutate input.
// When a key has interface type, callers must return comparable dynamic
// values. A slice or map key panics as with an ordinary Go map.
package collection

import "slices"

// Map transforms each element in input order.
func Map[T, U any](items []T, fn func(T) U) []U {
	out := make([]U, len(items))
	for i, item := range items {
		out[i] = fn(item)
	}
	return out
}

// Filter keeps matching elements in input order, reindexing from zero.
func Filter[T any](items []T, keep func(T) bool) []T {
	out := make([]T, 0)
	for _, item := range items {
		if keep(item) {
			out = append(out, item)
		}
	}
	return out
}

// Group holds elements sharing one key in their original order.
type Group[K comparable, T any] struct {
	Key   K
	Items []T
}

// GroupBy groups elements by Go map key equality. Groups appear in order
// of first occurrence. No conversion of numeric strings or booleans is done.
func GroupBy[T any, K comparable](items []T, key func(T) K) []Group[K, T] {
	out := make([]Group[K, T], 0)
	positions := make(map[K]int)
	for _, item := range items {
		k := key(item)
		i, ok := positions[k]
		if !ok {
			i = len(out)
			positions[k] = i
			out = append(out, Group[K, T]{Key: k})
		}
		out[i].Items = append(out[i].Items, item)
	}
	return out
}

// KeyBy indexes the last element for each key. Iteration order is unspecified.
func KeyBy[T any, K comparable](items []T, key func(T) K) map[K]T {
	out := make(map[K]T)
	for _, item := range items {
		out[key(item)] = item
	}
	return out
}

// Chunk splits items into independently writable slices of up to size
// elements. A non-positive size produces an empty result.
func Chunk[T any](items []T, size int) [][]T {
	if size <= 0 || len(items) == 0 {
		return [][]T{}
	}
	out := make([][]T, 0, 1+(len(items)-1)/size)
	for chunk := range slices.Chunk(items, size) {
		out = append(out, slices.Clone(chunk))
	}
	return out
}
