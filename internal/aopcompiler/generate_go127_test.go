//go:build go1.27

package aopcompiler

import (
	"strings"
	"testing"
)

func TestGenerateGenericMethod(t *testing.T) {
	dir := t.TempDir()
	testModule(t, dir)
	t.Chdir(dir)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	writeOverlayFile(t, "store.go", `//go:build go1.27

package sample
type Store[T any] struct{}
func (*Store[T]) Load[U any](key T) (v U) { return }
`)
	out, err := Generate(".", "(*Store[int]).Load[string]", "func", "", true)
	if err != nil || !strings.Contains(out, "//go:build go1.27") || !strings.Contains(out, "aop.Weave((*Store[int]).Load[string],") {
		t.Fatalf("%v\n%s", err, out)
	}
}
