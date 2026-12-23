// Package external checks a consumer compiled against a separate service interface.
package external

import (
	"context"

	"github.com/huangdijia/hyperf-go/src/weaving/example"
)

type Service interface {
	Step(context.Context, *example.Call) (string, error)
}

type Caller struct{ Subject Service }

func (caller Caller) Invoke(ctx context.Context, c *example.Call) (string, error) {
	c.Mark("external")
	return caller.Subject.Step(ctx, c)
}
