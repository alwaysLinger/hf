// Local acceptance for one job. Only the standard library and one capture directory.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
)

const event = "submit:job-42:v1"
const job = "job-42"

type item struct {
	Case               string
	Done               *bool
	Attempts, Receipts *int64
}
type stage struct {
	Case                              string
	Jobs, Index, Receipts, Deliveries []string
	Outbox, Effects                   [][]string
}

func load(name string, dst any) {
	data, err := os.ReadFile(filepath.Join(os.Args[1], name+".json"))
	if err != nil || json.Unmarshal(data, dst) != nil {
		fmt.Println("invalid", name)
		os.Exit(2)
	}
}
func check(ok bool, reason string) {
	if !ok {
		fmt.Println(reason)
		os.Exit(1)
	}
}
func main() {
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	var d []item
	var rows []stage
	load("drain", &d)
	load("rows", &rows)
	check(len(d) == 1 && d[0].Case == event, "event")
	e := d[0]
	if e.Done == nil || e.Attempts == nil || e.Receipts == nil || *e.Attempts < 0 || *e.Receipts < 0 {
		os.Exit(2)
	}
	check(*e.Done, "pending")
	check(*e.Attempts > 0, "attempts")
	check(*e.Receipts == 1, "receipt-count")
	states := map[string]stage{}
	for _, s := range rows {
		if _, dup := states[s.Case]; dup || s.Case == "" {
			os.Exit(2)
		}
		states[s.Case] = s
	}
	a, b := states["after_rollback"], states["end"]
	check(len(states) == 2 && a.Case != "" && b.Case != "", "checkpoints")
	check(a.Jobs != nil && a.Outbox != nil && a.Receipts != nil && a.Effects != nil && a.Index != nil && a.Deliveries != nil && len(a.Jobs)+len(a.Outbox)+len(a.Receipts)+len(a.Effects)+len(a.Index)+len(a.Deliveries) == 0, "rollback")
	check(slices.Equal(b.Jobs, []string{job}), "job")
	check(reflect.DeepEqual(b.Outbox, [][]string{{event, job, "submit"}}), "outbox")
	check(slices.Equal(b.Index, []string{job}), "index")
	check(slices.Equal(b.Receipts, []string{event}), "receipt-identity")
	check(reflect.DeepEqual(b.Effects, [][]string{{event, job}}), "effect")
	fmt.Println("pass")
}
