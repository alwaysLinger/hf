// Command probe observes explicit matches through the optional event adapter.
package main

import (
	"context"
	"encoding/json"
	"os"

	"example.org/hyperf-go/event"
)

func dispatcher() *event.NamedDispatcher {
	d, err := event.NewNamed(map[string][]string{
		"OrderPaid":        {"OrderEvent", "Auditable"},
		"OrderRefunded":    {"OrderEvent", "Auditable"},
		"OrderDraft":       {"OrderEvent"},
		"InventoryChecked": {"Auditable"},
	})
	must(err)
	return d
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func record(label string) event.Listener {
	return func(_ context.Context, p any) error {
		trace := p.(*[]string)
		*trace = append(*trace, label)
		return nil
	}
}

func dispatch(d *event.NamedDispatcher, name string) []string {
	trace := []string{}
	must(d.Dispatch(context.Background(), name, &trace))
	return trace
}

func main() {
	type row struct {
		Case  string   `json:"case"`
		Value []string `json:"value"`
	}
	var rows []row
	observe := func(test string, d *event.NamedDispatcher, name string) {
		rows = append(rows, row{test, dispatch(d, name)})
	}
	d := dispatcher()
	must(d.On("Auditable", 30, record("audit")))
	must(d.On("OrderEvent", 20, record("update_order")))
	must(d.On("OrderPaid", 10, record("send_receipt")))
	observe("polymorph_order_paid", d, "OrderPaid")
	observe("polymorph_order_refunded", d, "OrderRefunded")
	observe("polymorph_parent_only", d, "OrderDraft")
	observe("polymorph_interface_only", d, "InventoryChecked")
	observe("polymorph_unrelated", d, "UserDeleted")
	must(d.On("UserCreated", 0, record("welcome")))
	observe("polymorph_exact_fallback", d, "UserCreated")

	d = dispatcher()
	must(d.On("OrderEvent", 0, record("parent_first")))
	must(d.On("OrderPaid", 0, record("specific")))
	must(d.On("Auditable", 0, record("interface")))
	must(d.On("OrderEvent", 0, record("parent_last")))
	must(d.On("OrderPaid", 2, record("priority")))
	observe("polymorph_interleaved", d, "OrderPaid")

	d = dispatcher()
	repeat := record("repeat")
	must(d.On("Auditable", 0, repeat))
	must(d.On("OrderPaid", 0, repeat))
	must(d.On("Auditable", 0, repeat))
	observe("polymorph_duplicate", d, "OrderPaid")

	d = dispatcher()
	must(d.On("OrderEvent", 0, record("base")))
	dispatch(d, "OrderPaid")
	must(d.On("Auditable", 5, record("late")))
	observe("polymorph_late_cached", d, "OrderPaid")
	observe("polymorph_late_new_child", d, "OrderRefunded")

	d = dispatcher()
	dispatch(d, "OrderDraft")
	must(d.On("OrderEvent", 0, record("late_parent")))
	observe("polymorph_late_empty", d, "OrderDraft")
	observe("polymorph_late_sibling", d, "OrderPaid")

	must(json.NewEncoder(os.Stdout).Encode(rows))
}
