package aspect_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/huangdijia/hyperf-go/src/aspect"
)

type intMethod = aspect.Method[int, int]
type intAdvice = aspect.Around[int, int]

func TestBind(t *testing.T) {
	var trace []string
	wrap := func(tag string) intAdvice {
		return func(name string, next intMethod) intMethod {
			return func(ctx context.Context, in int) (int, error) {
				trace = append(trace, tag+"."+name)
				defer func() { trace = append(trace, tag+".done") }()
				return next(ctx, in+1)
			}
		}
	}
	parent := t.Context()
	body := func(ctx context.Context, in int) (int, error) {
		if ctx != parent {
			t.Error("lost request context")
		}
		trace = append(trace, "body")
		return in * 2, nil
	}
	fn, err := aspect.Bind("double", body, wrap("a"), wrap("b"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := fn(parent, 3)
	if got != 10 || err != nil || !slices.Equal(trace, []string{"a.double", "b.double", "body", "b.done", "a.done"}) {
		t.Fatalf("result=%d err=%v trace=%v", got, err, trace)
	}
}

func TestShortCircuit(t *testing.T) {
	denied := errors.New("denied")
	fn, err := aspect.Bind("lookup", func(context.Context, int) (int, error) {
		t.Fatal("unexpected delegation")
		return 0, nil
	}, func(_ string, _ intMethod) intMethod {
		return func(context.Context, int) (int, error) { return 0, denied }
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fn(t.Context(), 1); err != denied {
		t.Fatalf("got %v", err)
	}
}

func TestInvalidBinding(t *testing.T) {
	body := func(context.Context, int) (int, error) { return 0, nil }
	if _, err := aspect.Bind[int, int]("empty", nil); err == nil {
		t.Error("accepted nil body")
	}
	if _, err := aspect.Bind("empty", body, nil); err == nil {
		t.Error("accepted nil advice")
	}
	if _, err := aspect.Bind("empty", body, func(string, intMethod) intMethod { return nil }); err == nil {
		t.Error("accepted nil bound method")
	}
}
