package aopbench

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/hyperf/hf/aop"
)

func readByte(r io.Reader) int { return consumeByte(r) }

//go:noinline
func consumeByte(r io.Reader) int {
	var buf [1]byte
	if _, err := r.Read(buf[:]); err != nil {
		panic(err)
	}
	return int(buf[0])
}

func invoke(n int, callback func(int) int) int       { return invokeDirect(n, callback) }
func invokeDirect(n int, callback func(int) int) int { return callback(n) }
func first(values []int) int                         { return values[0] }

func copied(values []int) []int {
	result := slices.Clone(values)
	result[0]++
	return result
}

func clone(_ context.Context, p aop.Point) error {
	observe()
	aop.SetArg(p, "values", copied(aop.Arg[[]int](p, "values")))
	return p.Proceed()
}

var _ = aop.Weave(readByte, aop.WithAspect(aop.Func(proceed)))
var _ = aop.Weave(invoke, aop.WithAspect(aop.Func(proceed)))
var _ = aop.Weave(first, aop.WithAspect(aop.Func(clone)))

func resliceDirect(values ...int) int { return values[1:][0] }

// Measure equivalent operations without advice. In particular, a variadic
// literal may escape only when its slice passes through a writable slot.
func BenchmarkBusiness(b *testing.B) {
	values := []int{1, 2}
	run(b, []scenario{
		{"Reader/Direct", func(int) int { return consumeByte(strings.NewReader("x")) }, 'x', false},
		{"Reader/Woven", func(int) int { return readByte(strings.NewReader("x")) }, 'x', true},
		{"ResliceLiteral/Direct", func(n int) int { return resliceDirect(n, n+1) }, 2, false},
		{"ResliceLiteral/Woven", func(n int) int { return variadic(n, n+1) }, 2, true},
		{"UserCallback/Direct", func(n int) int { return invokeDirect(n, direct) }, 2, false},
		{"UserCallback/Woven", func(n int) int { return invoke(n, direct) }, 2, true},
		{"Copy/Direct", func(int) int { return copied(values)[0] }, 2, false},
		{"Copy/Woven", func(int) int { return first(values) }, 2, true},
	})
	if values[0] != 1 {
		b.Fatal("copy mutated caller's slice")
	}
}
