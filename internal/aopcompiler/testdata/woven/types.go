package sample

import "cmp"

type Store[K cmp.Ordered] struct{}

type Box[T ~int] struct{}
type Named[T any] struct{}
