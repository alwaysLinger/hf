package provider

import (
	"strings"
	"testing"
)

func TestAssemble(t *testing.T) {
	a := Source{"a.go:8", func() map[string]any { return map[string]any{"shop": map[string]any{"name": "A"}} }}
	b := Source{"b.go:2", func() map[string]any { return map[string]any{"shop": []any{1}} }}
	if _, e := Assemble(a, b); e == nil || !strings.Contains(e.Error(), "b.go:2") {
		t.Fatal(e)
	}
	if _, e := Assemble(Source{"a", func() map[string]any { return map[string]any{"dependencies": map[string]any{"X": "Y"}} }}); e == nil {
		t.Fatal("unsupported bindings ignored")
	}
}
