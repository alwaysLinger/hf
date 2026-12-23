// Command probe records intentional differences in DI and event registration.
package main

import (
	"context"
	"encoding/json"
	"os"

	"github.com/huangdijia/hyperf-go/src/di"
	"github.com/huangdijia/hyperf-go/src/event"
)

type InvoiceStore struct{ marker byte }
type InvoiceService struct{ Store *InvoiceStore }
type ReceiptPrinter struct{ marker byte }

type Auditable interface{ Audit() }
type OrderEvent struct{}
type OrderPaid struct{ OrderEvent }

func (*OrderPaid) Audit() {}

var _ Auditable = (*OrderPaid)(nil)

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func invoiceServiceAvailable() bool {
	invoices, err := di.Build(func(r *di.Registry) error {
		return di.Provide(r, func(*di.Container) (*InvoiceStore, error) {
			return &InvoiceStore{}, nil
		})
	})
	must(err)
	defer invoices.Close()
	store, err := di.Get[*InvoiceStore](invoices)
	must(err)
	service, err := di.Get[*InvoiceService](invoices)
	if err != nil {
		if err.Error() != "no provider for *main.InvoiceService" {
			panic(err)
		}
		return false
	}
	return service != nil && service.Store == store
}

func printerCallsBeforeGet() int {
	calls := 0
	printing, err := di.Build(func(r *di.Registry) error {
		return di.Provide(r, func(*di.Container) (*ReceiptPrinter, error) {
			calls++
			return &ReceiptPrinter{}, nil
		})
	})
	must(err)
	defer printing.Close()
	before := calls
	first, err := di.Get[*ReceiptPrinter](printing)
	must(err)
	again, err := di.Get[*ReceiptPrinter](printing)
	must(err)
	if first == nil || first != again || calls != 1 {
		panic("expected one shared printer after two lookups")
	}
	return before
}

func orderPaidListeners() []string {
	d := event.New()
	var trace []string
	record := func(name string) event.Listener {
		return func(_ context.Context, payload any) error {
			if _, ok := payload.(*OrderPaid); !ok {
				panic("unexpected event")
			}
			trace = append(trace, name)
			return nil
		}
	}
	must(d.On("Auditable", 30, record("audit")))
	must(d.On("OrderEvent", 20, record("update_order")))
	must(d.On("OrderPaid", 10, record("send_receipt")))
	must(d.Dispatch(context.Background(), "OrderPaid", &OrderPaid{}))
	return trace
}

func main() {
	type row struct {
		Case  string `json:"case"`
		Value any    `json:"value"`
	}
	rows := []row{
		{"di_unregistered_invoice_service", invoiceServiceAvailable()},
		{"di_printer_factory_calls_before_get", printerCallsBeforeGet()},
		{"event_order_paid_listeners", orderPaidListeners()},
	}
	must(json.NewEncoder(os.Stdout).Encode(rows))
}
