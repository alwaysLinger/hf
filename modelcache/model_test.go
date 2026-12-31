package modelcache

import (
	"testing"
	"time"
)

type entry struct{ ID, Label string }

func TestInvalidMapping(t *testing.T) {
	if _, err := New[entry, string](nil, time.Minute, nil, nil); err == nil {
		t.Fatal("missing mapping")
	}
}
