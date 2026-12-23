package feature

import (
	"g0b.local/common/check"
	"testing"
)

func TestAI(t *testing.T) { check.Run(t, New, 2) }
