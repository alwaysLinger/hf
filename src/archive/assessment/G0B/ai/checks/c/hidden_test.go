package feature

import (
	"context"
	"errors"
	core "g0b.local/common"
	"slices"
	"testing"
)

func TestAI(t *testing.T) {
	for _, k := range []string{"empty", "single", "nil", "order", "duplicate", "snapshot", "separate"} {
		t.Run(k, func(t *testing.T) {
			type key struct{}
			ctx := context.WithValue(context.Background(), key{}, k)
			res := core.Result{ID: "k", Operation: "retry", Changed: true}
			problem := errors.New("test")
			var got []string
			makeOne := func(tag string) core.Observer {
				return &ObserverFuncs{OnAudit: func(c context.Context, op, id string, e error) {
					if c != ctx || op != "retry" || id != "k" || e != problem {
						t.Error("audit arguments")
					}
					got = append(got, tag+"a")
				}, OnChanged: func(c context.Context, r core.Result) {
					if c != ctx || r != res {
						t.Error("event arguments")
					}
					got = append(got, tag+"c")
				}}
			}
			a, b := makeOne("1"), makeOne("2")
			in := []core.Observer{a, b}
			ids := []string{"1", "2"}
			switch k {
			case "empty":
				in = nil
				ids = nil
			case "single":
				in = in[:1]
				ids = ids[:1]
			case "nil":
				in = []core.Observer{nil, a, nil, b, nil}
			case "duplicate":
				in = []core.Observer{a, a}
				ids = []string{"1", "1"}
			}
			o := Fanout(in...)
			if k == "snapshot" {
				in[0] = b
				in[1] = nil
			}
			if k == "separate" {
				Fanout(b)
			}
			o.Changed(ctx, res)
			o.Audit(ctx, "retry", "k", problem)
			var want []string
			for _, s := range []string{"c", "a"} {
				for _, id := range ids {
					want = append(want, id+s)
				}
			}
			if !slices.Equal(want, got) {
				t.Fatalf("%v want %v", got, want)
			}
		})
	}
}
