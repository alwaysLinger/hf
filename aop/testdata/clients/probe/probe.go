// Package probe is imported by the client bindings and cannot import the clients.
package probe

import (
	"context"

	"github.com/hyperf/hf/aop"
)

// The tests call the selected methods synchronously and run in sequence.
var (
	Calls        []string
	LastGetValue string
)

func Trace(_ context.Context, p aop.Point) error {
	Calls = append(Calls, p.Meta().Method)
	return p.Proceed()
}
