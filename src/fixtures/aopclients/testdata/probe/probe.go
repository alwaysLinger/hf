// Package probe is imported by the clients' bindings, so it cannot import the clients.
package probe

import "github.com/hyperf/hf/src/aop"

// The tests call the selected methods synchronously and run in sequence.
var Calls []string

func Trace(p aop.Point) {
	Calls = append(Calls, p.Meta().Method)
	_ = p.Proceed()
}
