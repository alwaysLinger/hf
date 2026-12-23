// Package example is a woven service. It needs no constructor to install advice.
package example

import (
	"context"

	"github.com/huangdijia/hyperf-go/src/aspect"
)

// Target may be shared. Each caller owns its own Call.
type Target struct{}

type Call struct {
	Trace   []string
	Failure error
}

func (c *Call) Mark(label string) { c.Trace = append(c.Trace, label) }

func (t *Target) Outer(ctx context.Context, c *Call) (string, error) {
	c.Mark("outer")
	return t.Step(ctx, c)
}

//hyperf:weave Step audit:10 policy:100
func (t *Target) step(_ context.Context, c *Call) (string, error) {
	c.Mark("body")
	if c.Failure != nil {
		return "", c.Failure
	}
	return "ok", nil
}

type method = aspect.Method[*Call, string]

var (
	audit  = trace("audit")
	policy = trace("policy")
)

func trace(tag string) aspect.Around[*Call, string] {
	return func(name string, next method) method {
		return func(ctx context.Context, c *Call) (string, error) {
			c.Mark(tag + ".before:" + name)
			defer c.Mark(tag + ".finally")
			value, err := next(ctx, c)
			if err != nil {
				c.Mark(tag + ".catch:" + err.Error())
				return "", err
			}
			c.Mark(tag + ".after:" + value)
			return value, nil
		}
	}
}
