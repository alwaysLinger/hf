package aspect_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/huangdijia/hyperf-go/src/aspect"
)

func TestM19AspectRules(t *testing.T) {
	type rule = aspect.Rule[string, string]
	type method = aspect.Method[string, string]
	body := func(_ context.Context, key string) (string, error) { return key + "!", nil }
	trace := func(mark string) aspect.Around[string, string] {
		return func(name string, next method) method {
			return func(ctx context.Context, key string) (string, error) {
				first, err := next(ctx, key+mark)
				if _, again := next(ctx, key); !errors.Is(again, aspect.ErrNextCalled) {
					t.Errorf("unexpected second delegation on %s: %v", name, again)
				}
				return first, err
			}
		}
	}
	rules := []rule{
		{Methods: []string{"*"}, Advice: trace("B")},
		{Methods: []string{"Re*d", "Read*"}, Priority: 1, Advice: trace("A")},
		{Methods: []string{"*ad"}, Advice: trace("C")},
		{Methods: []string{"read*", "Re"}, Priority: 2, Advice: trace("X")},
	}
	fn, err := aspect.BindRules("Read", body, rules...)
	if err != nil || rules[0].Priority != 0 {
		t.Fatal("unexpected bind error or reordered input", err)
	}
	rules[1].Methods[0] = "Other"
	rules[1].Advice = nil
	ctx := t.Context()
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if got, err := fn(ctx, "key"); err != nil || got != "keyABC!" {
				t.Errorf("concurrent chain: %q %v", got, err)
			}
		})
	}
	wg.Wait()
	for _, bad := range []rule{
		{Methods: []string{"Read"}},
		{Advice: trace("bad")},
		{Methods: []string{"Read", ""}, Advice: trace("bad")},
		{Methods: []string{"Read?"}, Advice: trace("bad")},
		{Methods: []string{"[a-z]"}, Advice: trace("bad")},
		{Methods: []string{"Reader::Read"}, Advice: trace("bad")},
	} {
		if _, err := aspect.BindRules("Read", body, bad); err == nil {
			t.Errorf("accepted invalid rule %v", bad)
		}
	}
	if _, err := aspect.BindRules("", body); err == nil {
		t.Fatal("accepted empty name")
	}
	if _, err := aspect.BindRules[string, string]("Read", nil); err == nil {
		t.Fatal("accepted nil body")
	}
	t.Log("AOP method rules: 32 concurrent calls and 8 invalid configurations")
}
