// Command probe records only values, errors and call order observed at runtime.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/huangdijia/hyperf-go/src/pipeline"
)

func observe(name string) map[string]any {
	steps := []string{}
	record := func(label string, v int) { steps = append(steps, fmt.Sprintf("%s/%d", label, v)) }
	layer := func(id string) pipeline.Pipe[int] {
		return func(v int, next pipeline.Next[int]) (int, error) {
			record(id+".in", v)
			result, err := next(v + 1)
			if err != nil {
				return 0, err
			}
			record(id+".out", result)
			return result + 10, nil
		}
	}
	a, b := layer("a"), layer("b")
	stop := func(v int, _ pipeline.Next[int]) (int, error) { record("stop", v); return 0, nil }
	special := func(v int, next pipeline.Next[int]) (int, error) {
		record("special", v)
		if name == "pipe_error" {
			return 0, errors.New("pipe")
		}
		value, err := next(v)
		if err != nil {
			steps = append(steps, "caught/"+err.Error())
			if name == "retry" {
				return next(v + 1)
			}
			return 99, nil
		}
		switch name {
		case "twice":
			second, err := next(v + 2)
			return value + second, err
		case "post_error":
			return 0, errors.New("after")
		}
		return value, nil
	}
	dest := func(v int) (int, error) {
		record("dest", v)
		if name == "destination_error" || name == "catch" || name == "finally_replaces_error" || name == "retry" && v == 4 {
			return 0, errors.New("dest")
		}
		return v * 2, nil
	}
	p := new(pipeline.Pipeline[int]).Send(2)
	if name == "zero" {
		p.Send(0)
	}
	if name == "replace_finally" {
		p.Finally(func(int) error { steps = append(steps, "old"); return nil })
	}
	p.Finally(func(v int) error {
		record("finally", v)
		if name == "finally_error" || name == "finally_replaces_error" {
			return errors.New("finally")
		}
		return nil
	})
	switch name {
	case "identity", "destination", "zero":
		p.Through()
	case "short":
		p.Through(a, stop, b)
	case "twice", "pipe_error", "catch", "post_error", "retry":
		p.Through(a, special, b)
	case "replace_pipes":
		p.Through(stop).Through(b)
	default:
		p.Through(a, b)
	}

	values := []int{}
	message := ""
	add := func(value int, err error) {
		if err != nil {
			message = err.Error()
			return
		}
		values = append(values, value)
	}
	switch name {
	case "identity", "zero", "reuse":
		add(p.ThenReturn())
		if name == "reuse" && message == "" {
			add(p.Send(5).ThenReturn())
		}
	default:
		add(p.Then(dest))
	}
	return map[string]any{"results": values, "error": message, "steps": steps}
}

func main() {
	var out []map[string]any
	for _, name := range []string{
		"identity", "destination", "nested", "short", "twice", "pipe_error", "destination_error",
		"catch", "finally_error", "finally_replaces_error", "replace_pipes", "replace_finally",
		"reuse", "zero", "post_error", "retry",
	} {
		out = append(out, map[string]any{"case": "pipeline_" + name, "value": observe(name)})
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		log.Fatal(err)
	}
}
