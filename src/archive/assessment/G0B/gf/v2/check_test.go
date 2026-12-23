package adapter

import (
	core "g0b.local/common"
	"g0b.local/common/check"
	"testing"
)

func TestContract(t *testing.T) {
	makeApp := func(s core.Store, o core.Observer) core.App {
		a := New(s, o)
		if closeable, ok := a.HTTP.(interface{ Shutdown() error }); ok {
			t.Cleanup(func() {
				if e := closeable.Shutdown(); e != nil {
					t.Error(e)
				}
			})
		}
		return a
	}
	check.Run(t, makeApp, 2)
}
