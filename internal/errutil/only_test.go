package errutil

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestOnly(t *testing.T) {
	stop := context.Canceled
	wrapped := fmt.Errorf("worker: %w", stop)
	for _, err := range []error{stop, wrapped, errors.Join(stop, wrapped), fmt.Errorf("nested: %w", errors.Join(stop, wrapped))} {
		if !Only(err, stop) {
			t.Errorf("did not recognize pure cancellation: %v", err)
		}
	}
	cleanup := errors.New("retire consumer")
	for _, err := range []error{nil, context.DeadlineExceeded, cleanup, errors.Join(stop, cleanup), fmt.Errorf("nested: %w", errors.Join(wrapped, cleanup))} {
		if Only(err, stop) {
			t.Errorf("suppressed failure: %v", err)
		}
	}
	if Only(stop, nil) || Only(nil, nil) {
		t.Fatal("empty target")
	}
}
