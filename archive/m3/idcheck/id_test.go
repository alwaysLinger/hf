package idcheck

import (
	"math"
	"sync"
	"testing"
)

func TestLimits(t *testing.T) {
	for _, m := range []Meta{{DC: 32}, {Worker: -1}, {Seq: 4096}, {MS: 1 << 41}, {Epoch: 1}} {
		if _, err := Encode(m); err != ErrRange {
			t.Fatalf("accepted %+v", m)
		}
	}
	for _, wire := range []string{"", "-1", "00", "1.5", "+2", "9223372036854775808"} {
		if _, err := Decode(wire, EpochMS); err != ErrRange {
			t.Fatalf("accepted %s", wire)
		}
	}
	if _, err := Decode("4194304", math.MaxInt64); err != ErrRange {
		t.Fatal("epoch overflow")
	}
}
func TestNoTick(t *testing.T) {
	g := New(EpochMS, EpochMS, 0, 0)
	for range 4094 {
		if _, err := g.Next(EpochMS); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := g.Next(EpochMS, EpochMS); err != ErrExhausted {
		t.Fatal("expected bounded exhaustion")
	}
	id, err := g.Next(EpochMS + 1)
	if err != nil || id != "4194304" {
		t.Fatal(id, err)
	}
}
func TestOneNode(t *testing.T) {
	g := New(EpochMS, EpochMS, 7, 19)
	seen := sync.Map{}
	var wg sync.WaitGroup
	for range 128 {
		wg.Go(func() {
			wire, err := g.Next(EpochMS + 1)
			if err != nil {
				t.Error(err)
				return
			}
			if _, loaded := seen.LoadOrStore(wire, true); loaded {
				t.Error("duplicate", wire)
			}
		})
	}
	wg.Wait()
}
