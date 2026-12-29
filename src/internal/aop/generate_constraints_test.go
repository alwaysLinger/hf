package aop

import (
	"go/build"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateLegacyConstraints(t *testing.T) {
	for _, tc := range []struct{ name, header, flags string }{
		{"after block comment", "/* license */\n\n// +build private\n\n", ""},
		{"no blank before block comment", "// +build private\n/* license */\n\n", ""},
		{"package comment", "// +build private\n", ""},
		{"only before last blank", "\ufeff// +build feature\r\n\r\n// +build private\r\n", "-tags=feature"},
		{"modern takes precedence", "// +build private\n//go:build feature\n\n", "-tags=feature"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := bindingModule(t, "read.go", tc.header+"package sample\nfunc Read(){}\n")
			t.Chdir(dir)
			t.Setenv("GOFLAGS", tc.flags)
			path, err := Generate(".", "Read", "before", "Log", false)
			if err != nil {
				t.Fatal(err)
			}
			for _, tag := range []string{"other", "feature", "private"} {
				ctx := build.Default
				ctx.BuildTags = []string{tag}
				want, err := ctx.MatchFile(dir, "read.go")
				if err != nil {
					t.Fatal(err)
				}
				got, err := ctx.MatchFile(dir, filepath.Base(strings.TrimSpace(path)))
				if err != nil || got != want {
					t.Fatalf("tag %q: generated file matches %v, want %v, err %v", tag, got, want, err)
				}
			}
		})
	}
}
