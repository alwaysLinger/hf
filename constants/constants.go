// Package constants associates typed application codes with stable message keys.
// Translate the key per request, keeping the wire code independent of locale.
package constants

import "maps"

type Registry[T comparable] struct {
	keys     map[T]string
	fallback string
}

func New[T comparable](codes map[T]string, fallback string) *Registry[T] {
	return &Registry[T]{keys: maps.Clone(codes), fallback: fallback}
}

func (r *Registry[T]) Lookup(code T) (string, bool) {
	key, ok := r.keys[code]
	return key, ok
}

func (r *Registry[T]) Key(code T) string {
	if key, ok := r.Lookup(code); ok {
		return key
	}
	return r.fallback
}
