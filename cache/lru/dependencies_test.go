package lru_test

import (
	"testing"

	"github.com/hyperf/hf/internal/deptest"
)

func TestLocalStandardLibraryOnly(t *testing.T) {
	deptest.Check(t, "github.com/hyperf/hf/cache/lru")
}
