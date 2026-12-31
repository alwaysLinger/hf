//go:build go1.27

package sample

import (
	"context"
	"testing"

	"github.com/hyperf/hf/aop"
)

func TestGenericMethods(t *testing.T) {
	// The batch rule moves to index 1. Exact matches also drop the first element.
	type numbers []int
	ints := []int{10, 20, 30}
	words := []string{"a", "b", "c"}
	if got := (picker{}).At(ints, 0); got != 30 {
		t.Fatalf("picker.At[int, []int] = %d", got)
	}
	if got := (picker{}).At(numbers(ints), 0); got != 20 {
		t.Fatalf("picker.At[int, numbers] = %d", got)
	}

	s := new(Store[int])
	if got := s.At(words, 0); got != "c" {
		t.Fatalf("Store[int].At[string] = %q", got)
	}
	if got := new(Store[string]).At(words, 0); got != "b" {
		t.Fatalf("Store[string].At[string] = %q", got)
	}
	if got := s.At(ints, 0); got != 20 {
		t.Fatalf("Store[int].At[int] = %d", got)
	}
	if got := s.AtSlice(ints, 0); got != 30 {
		t.Fatalf("Store[int].AtSlice[[]int] = %d", got)
	}
	if got := s.AtSlice(numbers(ints), 0); got != 20 {
		t.Fatalf("Store[int].AtSlice[numbers] = %d", got)
	}
}

func TestGenericProcess(t *testing.T) {
	before := visits
	if err := (picker{}).Process[int](context.Background(), aop.Point{}); err != nil || visits != before+1 {
		t.Fatalf("generic Process skipped: %v, visits %d", err, visits-before)
	}
}

func BenchmarkGenericMethod(b *testing.B) {
	s := new(Store[int])
	words := []string{"a", "b", "c"}
	ints := []int{1, 2, 3}
	b.Run("BatchAndExact", func(b *testing.B) {
		for b.Loop() {
			if s.At(words, 0) != "c" {
				b.Fatal("bad result")
			}
		}
	})
	b.Run("BatchOnly", func(b *testing.B) {
		for b.Loop() {
			if s.At(ints, 0) != 2 {
				b.Fatal("bad result")
			}
		}
	})
	b.Run("Miss", func(b *testing.B) {
		type numbers []int
		for b.Loop() {
			if (Box[int]{}).First(numbers(ints)) != 1 {
				b.Fatal("bad result")
			}
		}
	})
}
