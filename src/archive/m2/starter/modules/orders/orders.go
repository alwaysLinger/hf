package orders

import (
	"context"
	"errors"

	"example.org/hyperf-go/aspect"
	"example.org/hyperf-go/di"
	"example.org/hyperf-go/event"
	"example.org/hyperf-go/kernel"
	"example.org/orders/modules/store"
)

func ConfigProvider() map[string]any {
	return map[string]any{"shop": map[string]any{"region": "cn"}}
}

type Formatter interface {
	Label(string, string, string) string
}
type Service struct {
	receipts  *di.Lazy[*store.Receipt]
	formatter Formatter
	events    *event.NamedDispatcher
}

func NewService(r *di.Lazy[*store.Receipt], f Formatter, events *event.NamedDispatcher) *Service {
	return &Service{r, f, events}
}

type Auditable interface{ Audit(string) }
type OrderEvent interface{ Update(string) }

//hyperf:event
type OrderPaid struct {
	ID    string   `json:"id"`
	Label string   `json:"label"`
	Steps []string `json:"steps"`
}

func (e *OrderPaid) Audit(s string)  { e.Steps = append(e.Steps, s) }
func (e *OrderPaid) Update(s string) { e.Steps = append(e.Steps, s) }

//hyperf:listen 10
func Send(_ context.Context, e *OrderPaid) error { e.Audit("receipt"); return nil }

//hyperf:listen 30
func Log(_ context.Context, e Auditable) error { e.Audit("audit"); return nil }

//hyperf:listen 20
func Apply(_ context.Context, e OrderEvent) error { e.Update("state"); return nil }

// Checkout exercises a self call. Every caller enters the generated public method.
func (s *Service) Checkout(ctx context.Context, id string) (*OrderPaid, error) {
	return s.Pay(ctx, &OrderPaid{ID: id})
}

//hyperf:weave Pay logCall:10 policy:100
func (s *Service) pay(ctx context.Context, e *OrderPaid) (*OrderPaid, error) {
	e.Audit("body")
	r, err := s.receipts.Get()
	if err != nil {
		return e, err
	}
	e.Label = s.formatter.Label(r.Prefix, r.Region, e.ID)
	return e, kernel.Publish(ctx, s.events, e)
}

type method = aspect.Method[*OrderPaid, *OrderPaid]

func policy(_ string, next method) method {
	return func(ctx context.Context, e *OrderPaid) (*OrderPaid, error) {
		e.Audit("policy.before")
		if e.ID == "" || e.ID == "0" {
			return e, errors.New("invalid order")
		}
		out, err := next(ctx, e)
		e.Audit("policy.after")
		return out, err
	}
}
func logCall(_ string, next method) method {
	return func(ctx context.Context, e *OrderPaid) (*OrderPaid, error) {
		e.Audit("log.before")
		out, err := next(ctx, e)
		e.Audit("log.after")
		return out, err
	}
}
