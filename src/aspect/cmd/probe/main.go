// Command probe exercises the same routes as the isolated Hyperf proxy fixture.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/huangdijia/hyperf-go/src/aspect"
	"github.com/huangdijia/hyperf-go/src/di"
)

type call struct {
	trace   []string
	failure error
}

func (c *call) mark(label string) { c.trace = append(c.trace, label) }

type method = aspect.Method[*call, string]

type target struct {
	step method
}

func newTarget(woven bool) (*target, error) {
	t := &target{}
	var advice []aspect.Around[*call, string]
	if woven {
		advice = append(advice, stepAspect)
	}
	step, err := aspect.Bind("step", t.body, advice...)
	if err != nil {
		return nil, err
	}
	t.step = step
	return t, nil
}

func (t *target) Outer(ctx context.Context, c *call) (string, error) {
	c.mark("outer")
	return t.Step(ctx, c)
}

func (t *target) Step(ctx context.Context, c *call) (string, error) {
	return t.step(ctx, c)
}

func (t *target) body(_ context.Context, c *call) (string, error) {
	c.mark("body")
	if c.failure != nil {
		return "", c.failure
	}
	return "ok", nil
}

func stepAspect(name string, next method) method {
	return func(ctx context.Context, c *call) (string, error) {
		c.mark("before:" + name)
		defer c.mark("finally")
		value, err := next(ctx, c)
		if err != nil {
			c.mark("catch:" + err.Error())
			return "", err
		}
		c.mark("after:" + value)
		return value, nil
	}
}

type observation struct {
	Trace  []string `json:"trace"`
	Result any      `json:"result"`
	Throw  any      `json:"throw"`
}

func observe(invoke method, failure error) observation {
	c := &call{failure: failure}
	value, err := invoke(context.Background(), c)
	out := observation{Trace: c.trace}
	switch {
	case err == nil:
		out.Result = value
	case err == failure:
		out.Throw = "same_exception"
	default:
		out.Throw = "other_exception"
	}
	return out
}

type row struct {
	Case  string      `json:"case"`
	Value observation `json:"value"`
}

func run(mode string) ([]row, error) {
	woven := mode == "woven"
	container, err := di.Build(func(r *di.Registry) error {
		return di.Provide(r, func(*di.Container) (*target, error) {
			return newTarget(woven)
		})
	})
	if err != nil {
		return nil, err
	}
	defer container.Close()
	shared, err := di.Get[*target](container)
	if err != nil {
		return nil, err
	}
	fresh, err := newTarget(woven)
	if err != nil {
		return nil, err
	}

	var rows []row
	for _, owner := range []struct {
		name    string
		subject *target
	}{
		{"container", shared}, {"new_after_init", fresh},
	} {
		for _, route := range []struct {
			name   string
			invoke method
		}{
			{"direct", owner.subject.Step}, {"self", owner.subject.Outer},
		} {
			prefix := mode + "_" + owner.name + "_" + route.name + "_"
			rows = append(rows,
				row{prefix + "ok", observe(route.invoke, nil)},
				row{prefix + "throw", observe(route.invoke, errors.New("abort"))},
			)
		}
	}
	return rows, nil
}

func main() {
	var rows []row
	for _, mode := range []string{"plain", "woven"} {
		values, err := run(mode)
		if err != nil {
			panic(err)
		}
		rows = append(rows, values...)
	}
	if err := json.NewEncoder(os.Stdout).Encode(rows); err != nil {
		panic(err)
	}
}
