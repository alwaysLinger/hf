package sample

import "testing"

func TestImportedListener(t *testing.T) {
	if got := increased[string](1); got != 3 {
		t.Fatalf("default instance = %d, want 3", got)
	}
	if got := increased[int](1); got != 6 {
		t.Fatalf("explicit instance = %d, want 6", got)
	}
	if n := testing.AllocsPerRun(100, func() { increased[int](1) }); n != 0 {
		t.Fatalf("cross-package listener allocated %g times", n)
	}
}

func BenchmarkImportedListener(b *testing.B) {
	for b.Loop() {
		if got := increased[int](1); got != 6 {
			b.Fatalf("listener returned %d, want 6", got)
		}
	}
}
