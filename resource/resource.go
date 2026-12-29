// Package resource projects an explicit public representation of a domain
// object. It never automatically embeds a model or infers the caller's URL.
package resource

import "errors"

// Project uses the caller's projection without a data wrapper.
func Project[T, R any](model T, project func(T) R) R { return project(model) }

// When delays evaluation of an optional field. Use omitempty on a pointer
// field to omit a denied field and still include an allowed zero value.
func When[T any](include bool, get func() T) *T {
	if !include {
		return nil
	}
	value := get()
	return &value
}

type Envelope[T any] struct {
	Data T              `json:"data"`
	Meta map[string]any `json:"meta,omitempty"`
}

func One[T, R any](model T, project func(T) R) Envelope[R] {
	return Envelope[R]{Data: Project(model, project)}
}

// Collection preserves input order and normalizes an empty collection to [].
func Collection[T, R any](models []T, project func(T) R) Envelope[[]R] {
	data := make([]R, len(models))
	for i, model := range models {
		data[i] = Project(model, project)
	}
	return Envelope[[]R]{Data: data}
}

type Meta struct {
	CurrentPage int `json:"current_page"`
	PerPage     int `json:"per_page"`
	LastPage    int `json:"last_page"`
	Total       int `json:"total"`
}

type Links struct {
	First string  `json:"first"`
	Last  string  `json:"last"`
	Prev  *string `json:"prev"`
	Next  *string `json:"next"`
}

type Page[T any] struct {
	Data  []T    `json:"data"`
	Meta  Meta   `json:"meta"`
	Links *Links `json:"links,omitempty"`
}

var ErrPage = errors.New("resource: inconsistent pagination")

// Paginate expects the rows of one page and the total from the same snapshot.
// An empty result has exactly one empty page. Inconsistent sizes are rejected
// before projection so mistakes cannot accidentally expose another page's rows.
func Paginate[T, R any](rows []T, page, perPage, total int, project func(T) R) (Page[R], error) {
	if page < 1 || perPage < 1 || total < 0 || project == nil {
		return Page[R]{}, ErrPage
	}
	last := 1
	if total != 0 {
		last += (total - 1) / perPage
	}
	if page > last || len(rows) != min(perPage, total-(page-1)*perPage) {
		return Page[R]{}, ErrPage
	}
	return Page[R]{
		Data: Collection(rows, project).Data,
		Meta: Meta{CurrentPage: page, PerPage: perPage, LastPage: last, Total: total},
	}, nil
}

// WithLinks returns a copy with navigation URLs built by the caller. Passing
// nil removes links. Only valid page numbers are passed to the callback.
func (p Page[T]) WithLinks(build func(int) string) Page[T] {
	p.Links = nil
	if build == nil || p.Meta.CurrentPage < 1 || p.Meta.CurrentPage > p.Meta.LastPage {
		return p
	}
	cur, last := p.Meta.CurrentPage, p.Meta.LastPage
	p.Links = &Links{
		First: build(1), Last: build(last),
		Prev: When(cur > 1, func() string { return build(cur - 1) }),
		Next: When(cur < last, func() string { return build(cur + 1) }),
	}
	return p
}
