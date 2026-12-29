package feature

import (
	"context"

	core "g0b.local/common"
)

// Fanout forwards each event synchronously to the non-nil listeners in order.
func Fanout(listeners ...core.Observer) core.Observer {
	observers := make([]core.Observer, 0, len(listeners))
	for _, listener := range listeners {
		if listener != nil {
			observers = append(observers, listener)
		}
	}

	return ObserverFuncs{
		OnChanged: func(ctx context.Context, result core.Result) {
			for _, observer := range observers {
				observer.Changed(ctx, result)
			}
		},
		OnAudit: func(ctx context.Context, op, id string, err error) {
			for _, observer := range observers {
				observer.Audit(ctx, op, id, err)
			}
		},
	}
}
