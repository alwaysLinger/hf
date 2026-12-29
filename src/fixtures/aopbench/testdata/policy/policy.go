// Package policy tests private advice used from a different package.
package policy

import "github.com/hyperf/hf/src/aop"

type Role string

var Observed Role

var Check = aop.Annotate[Role](aop.Around(check))

func check(p aop.Point) error {
	role, ok := aop.Annotation[Role](p)
	if !ok || role != "read" {
		return aop.ErrBinding
	}
	Observed = role
	return p.Proceed()
}
