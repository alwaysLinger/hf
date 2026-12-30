package catalog

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
)

func TestTypedRead(t *testing.T) {
	r := NewReader()
	if got, err := r.ReadThrough(t.Context(), " private "); got != "" || err == nil || err.Error() != "denied" {
		t.Fatalf("guard missed padded key: %q %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := r.ReadThrough(ctx, "42"); got != "" || !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation", got, err)
	}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			key := strconv.Itoa(i)
			if got, err := r.ReadThrough(t.Context(), " "+key+" "); got != "checked:item:"+key || err != nil {
				t.Errorf("key=%s got %q %v", key, got, err)
			}
		})
	}
	wg.Wait()
}
