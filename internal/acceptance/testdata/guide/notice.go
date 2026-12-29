package notice

import (
	"context"
	"strings"

	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/kernel"
)

//hyperf:event
type Created struct {
	Steps []string
}

//hyperf:listen 10
func Notify(_ context.Context, e *Created) error {
	e.Steps = append(e.Steps, "notify")
	return nil
}

//hyperf:listen 50
func Audit(_ context.Context, e *Created) error {
	e.Steps = append(e.Steps, "audit")
	return nil
}

//hyperf:command notice send
func Send(ctx context.Context, _ []string, bus *event.NamedDispatcher) (string, error) {
	e := &Created{}
	if err := kernel.Publish(ctx, bus, e); err != nil {
		return "", err
	}
	return strings.Join(e.Steps, ","), nil
}
