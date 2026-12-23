package main

import (
	"os"
	"strings"
	"testing"
)

func TestCommands(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("go.mod", []byte("module example.org/hgc\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{"new a kit", "check a", "gen a", "new b manual"} {
		if err := run(strings.Fields(args)); err != nil {
			t.Errorf("%q failed: %v", args, err)
		}
	}
	for _, args := range []string{"", "make a", "new", "new a", "gen", "check", "check a b", "new a kit more"} {
		if err := run(strings.Fields(args)); err == nil || err.Error() != usage {
			t.Errorf("%q should print usage, got %v", args, err)
		}
	}
}
