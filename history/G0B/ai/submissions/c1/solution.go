package feature

import (
	"context"

	core "g0b.local/common"
)

// Fanout forwards events synchronously to each non-nil listener in order.
func Fanout(listeners ...core.Observer) core.Observer {
	observers := make([]core.Observer, 0, len(listeners))
	for _, listener := range listeners {
		if listener != nil {
			observers = append(observers, listener)
		}
	}

	onChanged := func(ctx context.Context, result core.Result) {
		for _, observer := range observers {
			observer.Changed(ctx, result)
		}
	}
	onAudit := func(ctx context.Context, op, id string, err error) {
		for _, observer := range observers {
			observer.Audit(ctx, op, id, err)
		}
	}
	return ObserverFuncs{OnChanged: onChanged, OnAudit: onAudit}
}
