package sample

import (
	"context"
	"testing"

	"github.com/hyperf/hf/aop"
)

func TestWoven(t *testing.T) {
	if order != "ABC" {
		t.Fatal(order)
	}
	limiter.Count = 0
	u := new(user)
	if n, err := u.ReadA(20); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := u.ReadB(20); n != 4 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := u.ReadSkip(20); n != 20 || err != failure {
		t.Fatal(n, err)
	}
	if Caught() != 7 {
		t.Fatal("not recovered")
	}
	if Forward(context.Background()) != 9 || NoContext(0, context.Background()) != 9 {
		t.Fatal("context")
	}
	defer func() {
		e, ok := recover().(aop.UnhandledError)
		if !ok || e.Err != failure || e.Meta.Method != "Escaped" {
			t.Fatal(e)
		}
	}()
	Escaped()
	t.Fatal("error must escape")
}

func TestAnnotationEvaluation(t *testing.T) {
	reads = 0
	Tagged(true)
	if reads != 1 {
		t.Fatalf("outer layer returned before reading: got %d evaluations, want 1", reads)
	}
	reads = 0
	Tagged(false)
	if reads != 3 {
		t.Fatalf("outer layer and two attempts: got %d evaluations, want 3", reads)
	}
}

func TestInitializationOrder(t *testing.T) {
	if configured() != 42 {
		t.Fatal("named callback provider")
	}
	if initializers != "012" || targetOrder != "ba" || recursive(2) != 1 {
		t.Fatalf("initializer order %q %q", initializers, targetOrder)
	}
}

func TestBatchSkipsProcess(t *testing.T) {
	recorded = ""
	tr := tracker[context.Context]{}
	tr.Load()
	_ = tr.Process(context.Background(), aop.Point{})
	d := dependent[context.Context, error]{}
	d.Load()
	_ = d.Process(context.Background(), aop.Point{})
	i := implicit[context.Context, error]{}
	i.Load()
	_ = i.Process(context.Background(), aop.Point{})
	if recorded != "LoadLoadLoad" {
		t.Fatal(recorded)
	}
}
