package sample

import (
	"context"
	"testing"
)

func TestDispatch(t *testing.T) {
	calls, ends, checks, visits = 0, 0, 0, 0
	got, n, err := new(Store[int]).Load(1)
	if got != 0 || n != 0 || err != nil || calls != 1 || ends != 1 {
		t.Fatal(got, n, err, calls, ends)
	}
	s, n, err := new(Store[string]).Load("left", "right")
	if s != "left" || n != 3 || err != nil || calls != 2 || ends != 2 {
		t.Fatal(s, n, err, calls, ends)
	}
	if Echo[error](nil) != nil || Echo[context.Context](nil) != nil || Echo(3) != 3 || Echo(T(4)) != 4 {
		t.Fatal("echo")
	}
	if checks != 3 || visits != 4 {
		t.Fatal("dispatch", checks, visits)
	}
	_ = new(Store[int]).Count()
	if visits != 5 {
		t.Fatal("blank receiver")
	}
	finalized = 0
	if got := Read(scope(1)); got != 2 || finalized != 5 {
		t.Fatal("retry", got, finalized)
	}
	if a0, b0, err := PairInts(false); err != nil || a0 != 1 || b0 != 50 {
		t.Fatalf("PairInts(false) = (%d, %d, %v), want (1, 50, nil)", a0, b0, err)
	}
	if a1, b1, err := PairInts(true); err != nil || a1 != 40 || b1 != 0 {
		t.Fatalf("PairInts(true) = (%d, %d, %v), want (40, 0, nil)", a1, b1, err)
	}
}

func TestShadowedReceiverNames(t *testing.T) {
	before := visits
	if (Box[int]{}).Copy(1) != 1 || (Named[int]{}).Echo(2) != 2 || (Store[int]{}).Value(3) != 3 || visits-before != 3 {
		t.Fatal("wrong receiver specialization")
	}
}

// Use caller-owned storage to measure the framework separately from the slice.
func BenchmarkVariadicContext(b *testing.B) {
	vals := []int{1, 2}
	ctx := scope(1)
	b.ReportAllocs()
	for b.Loop() {
		if got := Load(ctx, vals...); got != 12 {
			b.Fatalf("got %d, want overridden context (10) + second argument (2)", got)
		}
	}
}

func TestVersionedMethod(t *testing.T) {
	if got := (Box[int]{}).First([]int{40}); got != 42 {
		t.Fatalf("Box.First = %d", got)
	}
}
