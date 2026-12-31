package configpath

import (
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	path := "app2.smtp_v2.port_1"
	parts, err := Parse(path)
	if err != nil || !slices.Equal(parts, []string{"app2", "smtp_v2", "port_1"}) || ValidSegment(path) {
		t.Fatalf("expected three distinct segments, got %q, %v", parts, err)
	}
	for _, bad := range []string{"", ".x", "x.", "x..y", "x._y", "x.y_", "x.y__z", "x.Y", "x.y-z", "1a", "x.2", "x.中文", "x.y\n"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("accepted malformed path %q", bad)
		}
	}
	full := strings.Repeat("a.", 31) + "b"
	if parts, err := Parse(full); err != nil || len(parts) != 32 {
		t.Fatalf("expected 32 segments, got %q, %v", parts, err)
	}
	if _, err := Parse(full + "."); err != ErrTooDeep {
		t.Fatalf("depth must take precedence over segment syntax, got %v", err)
	}
}
