package feature

import (
	"context"
	core "g0b.local/common"
)

type ObserverFuncs struct {
	OnChanged func(context.Context, core.Result)
	OnAudit   func(context.Context, string, string, error)
}

func (o ObserverFuncs) Changed(c context.Context, r core.Result)          { o.OnChanged(c, r) }
func (o ObserverFuncs) Audit(c context.Context, op, id string, err error) { o.OnAudit(c, op, id, err) }
