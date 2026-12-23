// Command probe emits the same ordered observations as the Hyperf proxy worker.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/huangdijia/hyperf-go/src/aspect"
	"github.com/huangdijia/hyperf-go/src/di"
	"github.com/huangdijia/hyperf-go/src/weaving/example"
	"github.com/huangdijia/hyperf-go/src/weaving/external"
)

type method = aspect.Method[*example.Call, string]

func job(t *example.Target) method {
	return func(ctx context.Context, c *example.Call) (string, error) {
		queue := make(chan method, 1)
		queue <- t.Step
		c.Mark("job")
		return (<-queue)(ctx, c)
	}
}

type observation struct {
	Trace  []string `json:"trace"`
	Result any      `json:"result"`
	Throw  any      `json:"throw"`
}

type row struct {
	Case  string      `json:"case"`
	Value observation `json:"value"`
}

func observe(invoke method, failure error) observation {
	c := &example.Call{Failure: failure}
	value, err := invoke(context.Background(), c)
	out := observation{Trace: c.Trace}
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

func run() ([]row, error) {
	container, err := di.Build(func(r *di.Registry) error {
		return di.Provide(r, func(*di.Container) (*example.Target, error) {
			return &example.Target{}, nil
		})
	})
	if err != nil {
		return nil, err
	}
	defer container.Close()
	shared, err := di.Get[*example.Target](container)
	if err != nil {
		return nil, err
	}
	var rows []row
	for _, owner := range []struct {
		name   string
		target *example.Target
	}{{"container", shared}, {"new", &example.Target{}}} {
		t := owner.target
		for _, route := range []struct {
			name   string
			invoke method
		}{
			{"direct", t.Step},
			{"self", t.Outer},
			{"external", external.Caller{Subject: t}.Invoke},
			{"job", job(t)},
		} {
			prefix := owner.name + "_" + route.name + "_"
			rows = append(rows,
				row{prefix + "ok", observe(route.invoke, nil)},
				row{prefix + "throw", observe(route.invoke, errors.New("abort"))},
			)
		}
	}
	return rows, nil
}

func main() {
	rows, err := run()
	if err != nil {
		panic(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(rows); err != nil {
		panic(err)
	}
}
