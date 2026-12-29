package poolcheck_test

import (
	"context"
	"testing"
	"time"

	"example.org/hyperf-go/poolcheck"
)

func TestPool(t *testing.T) {
	for label, reset := range map[string]bool{"isolated": true, "leak_control": false} {
		t.Run(label, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			r, err := poolcheck.Run(ctx, reset)
			t.Logf("%+v", r)
			if err != nil {
				t.Fatal(err)
			}
			if !r.WaitCanceled || r.First != 1 || r.Second != 1 || r.Replacement != 2 || r.Closed != 2 ||
				(r.Observed == "alice") != !reset {
				t.Fatal("unexpected observations")
			}
		})
	}
}
