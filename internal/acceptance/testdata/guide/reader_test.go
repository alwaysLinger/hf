package catalog

import "testing"

func TestReadThrough(t *testing.T) {
	r := NewReader()
	if got, err := r.ReadThrough(t.Context(), "42"); got != "item:42" || err != nil {
		t.Fatalf("read: %q, %v", got, err)
	}
	if got, err := r.ReadThrough(t.Context(), "private"); got != "" || err == nil || err.Error() != "denied" {
		t.Fatalf("guard: %q, %v", got, err)
	}
}
