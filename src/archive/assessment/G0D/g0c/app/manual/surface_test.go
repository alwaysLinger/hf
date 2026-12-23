package main

import "testing"

// TestBehaviorSurface locks the exposed action list, including extra aliases.
func TestBehaviorSurface(t *testing.T) {
	want := map[string]bool{"withdraw": true, "restore": true}
	for _, a := range routes().Actions {
		if !want[a.Name] {
			t.Fatalf("unexpected or duplicate action %q", a.Name)
		}
		delete(want, a.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing actions: %v", want)
	}
}
