package pipeline_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/huangdijia/hyperf-go/src/pipeline"
)

func TestOrderAndMultipleNext(t *testing.T) {
	var p pipeline.Pipeline[string]
	var trace []string
	layer := func(v string, next pipeline.Next[string]) (string, error) {
		trace = append(trace, "before:"+v)
		res, err := next(v + "!")
		trace = append(trace, "after:"+res)
		return res + "?", err
	}
	twice := func(v string, next pipeline.Next[string]) (string, error) {
		a, err := next(v + "a")
		if err != nil {
			return "", err
		}
		b, err := next(v + "b")
		return a + b, err
	}
	pipes := []pipeline.Pipe[string]{twice, layer}
	p.Send("x").Through(pipes...).Finally(func(v string) error { trace = append(trace, "finish:"+v); return nil })
	pipes[1] = nil
	got, err := p.ThenReturn()
	want := []string{"before:xa", "after:xa!", "before:xb", "after:xb!", "finish:x"}
	if got != "xa!?xb!?" || err != nil || !slices.Equal(trace, want) {
		t.Fatalf("%q %v %v", got, err, trace)
	}
}

func TestReplacementAndShortCircuit(t *testing.T) {
	var p pipeline.Pipeline[int]
	if v, err := p.ThenReturn(); v != 0 || err != nil {
		t.Fatal(v, err)
	}
	calls := 0
	p.Send(1).Through(func(v int, next pipeline.Next[int]) (int, error) { return v + 4, nil }, nil)
	p.Finally(func(v int) error { t.Fatal("old finalizer"); return nil })
	p.Finally(func(v int) error { calls++; return nil })
	v, err := p.Then(func(int) (int, error) { t.Fatal("unreachable"); return 0, nil })
	if v != 5 || err != nil || calls != 1 {
		t.Fatal(v, err, calls)
	}
	if v, err = p.Through().Send(7).ThenReturn(); v != 7 || err != nil || calls != 2 {
		t.Fatal(v, err, calls)
	}
	if _, err = p.Through(nil).ThenReturn(); err == nil || calls != 3 {
		t.Fatal("missing nil pipe error")
	}
	if _, err = p.Then(nil); err == nil || calls != 3 {
		t.Fatal("nil destination must fail before running")
	}
}

func TestErrorAndFinalizer(t *testing.T) {
	var p pipeline.Pipeline[int]
	destErr, finishErr := errors.New("dest"), errors.New("finish")
	dest := func(int) (int, error) { return 0, destErr }
	if _, err := p.Then(dest); err != destErr {
		t.Fatal(err)
	}
	p.Through(func(v int, next pipeline.Next[int]) (int, error) {
		if _, err := next(v); err != destErr {
			t.Fatal(err)
		}
		return 8, nil
	})
	if v, err := p.Then(dest); v != 8 || err != nil {
		t.Fatal(v, err)
	}
	p.Finally(func(int) error { return finishErr })
	if v, err := p.Then(dest); err != finishErr || v != 0 {
		t.Fatal(v, err)
	}
	if _, err := p.Through().Then(dest); err != finishErr {
		t.Fatal(err)
	}
}

func TestPanicUnwinds(t *testing.T) {
	var p pipeline.Pipeline[int]
	finished := false
	defer func() {
		if recover() != "boom" || !finished {
			t.Error("panic or finalizer lost")
		}
	}()
	p.Send(42).Finally(func(v int) error { finished = v == 42; return nil }).Then(func(int) (int, error) { panic("boom") })
}
