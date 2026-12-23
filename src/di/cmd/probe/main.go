// Command probe observes typed container bindings and their lifetimes.
package main

import (
	"encoding/json"
	"os"

	"github.com/huangdijia/hyperf-go/src/di"
)

type counter interface{ Next() int }
type memoryCounter struct{ number int }

func (c *memoryCounter) Next() int {
	c.number++
	return c.number
}

type service struct{ counter counter }
type ticket struct {
	serial  int
	counter counter
}
type unbound interface{ Missing() }

func bindings(r *di.Registry) error {
	if err := di.Provide(r, func(c *di.Container) (*service, error) {
		dep, err := di.Get[counter](c)
		if err != nil {
			return nil, err
		}
		return &service{dep}, nil
	}); err != nil {
		return err
	}
	if err := di.Provide[counter](r, func(*di.Container) (counter, error) {
		return &memoryCounter{}, nil
	}); err != nil {
		return err
	}
	calls := 0
	return di.Provide(r, func(c *di.Container) (*ticket, error) {
		dep, err := di.Get[counter](c)
		if err != nil {
			return nil, err
		}
		calls++
		return &ticket{calls, dep}, nil
	})
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func closeContainer(c *di.Container) {
	if err := c.Close(); err != nil {
		panic(err)
	}
}

func missing(value unbound, err error) bool {
	if err == nil || value != nil {
		panic("the unbound interface unexpectedly resolved")
	}
	if err.Error() != "no provider for main.unbound" {
		panic(err)
	}
	return true
}

func main() {
	type row struct {
		Case  string `json:"case"`
		Value any    `json:"value"`
	}
	var rows []row
	add := func(name string, value any) { rows = append(rows, row{name, value}) }
	c := must(di.Build(bindings))
	defer closeContainer(c)
	s := must(di.Get[*service](c))
	dep := must(di.Get[counter](c))
	_, concrete := s.counter.(*memoryCounter)
	add("di_interface", []bool{concrete, s.counter == dep})
	add("di_get_shared", s == must(di.Get[*service](c)))
	first := must(di.Make[*service](c))
	second := must(di.Make[*service](c))
	add("di_make_fresh", []bool{first != s, second != first, second != s})
	add("di_make_keeps_get", s == must(di.Get[*service](c)))
	add("di_shared_dependency", []bool{first.counter == dep, second.counter == dep})
	add("di_dependency_state", []int{s.counter.Next(), first.counter.Next(), second.counter.Next()})

	otherContainer := must(di.Build(bindings))
	defer closeContainer(otherContainer)
	other := must(di.Get[*service](otherContainer))
	add("di_isolation", []any{other != s, other.counter != dep, other.counter.Next(), dep.Next()})

	t := must(di.Get[*ticket](c))
	again := must(di.Get[*ticket](c))
	fresh := must(di.Make[*ticket](c))
	add("di_factory_identity", []bool{t == again, t != fresh, t == must(di.Get[*ticket](c))})
	add("di_factory_calls", []int{t.serial, again.serial, fresh.serial})
	add("di_factory_dependency", []bool{t.counter == dep, fresh.counter == dep})
	add("di_missing_get", missing(di.Get[unbound](c)))
	add("di_missing_make", missing(di.Make[unbound](c)))

	if err := json.NewEncoder(os.Stdout).Encode(rows); err != nil {
		panic(err)
	}
}
