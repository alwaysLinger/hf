package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testBuildPair(t *testing.T, dir string, data string) *buildSnapshot {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	sum := fmt.Sprintf("%x  app\n", sha256.Sum256([]byte(data)))
	for name, contents := range map[string]string{"app": data, "SHA256SUMS": sum} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0700); err != nil {
			t.Fatal(err)
		}
	}
	b, err := previousBuild(dir, true)
	if err != nil || b == nil {
		t.Fatal(err)
	}
	return b
}

func TestBuildPublishChanged(t *testing.T) {
	root := t.TempDir()
	dest, stage := filepath.Join(root, "dist"), filepath.Join(root, "stage")
	before := testBuildPair(t, dest, "old")
	testBuildPair(t, stage, "new")
	lock := filepath.Join(root, ".hf-build.lock")
	if err := os.Mkdir(lock, 0700); err != nil {
		t.Fatal(err)
	}
	if err := publishBuild(stage, dest, before); err == nil {
		t.Fatal("published while locked")
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dest, filepath.Join(root, "moved")); err != nil {
		t.Fatal(err)
	}
	another := testBuildPair(t, dest, "old")
	if err := publishBuild(stage, dest, before); err == nil {
		t.Fatal("replaced another build")
	}
	if err := publishBuild(stage, dest, nil); err == nil {
		t.Fatal("overwrote a concurrent first build")
	}
	modified := testBuildPair(t, dest, "different")
	if err := publishBuild(stage, dest, another); err == nil {
		t.Fatal("lost in-place changes")
	}
	if current, err := previousBuild(dest, true); err != nil || !modified.matches(current) {
		t.Fatal("changed existing output", err)
	}
}

func TestBuildPublishRollback(t *testing.T) {
	for _, occupied := range []bool{false, true} {
		t.Run(fmt.Sprintf("occupied=%t", occupied), func(t *testing.T) {
			root := t.TempDir()
			dest, stage := filepath.Join(root, "dist"), filepath.Join(root, "stage")
			before := testBuildPair(t, dest, "old")
			candidate := testBuildPair(t, stage, "new")
			fail := errors.New("injected publication failure")
			var backup string
			var other *buildSnapshot
			rename := func(from, to string) error {
				if from == dest {
					backup = to
				}
				if from == stage {
					if occupied {
						other = testBuildPair(t, dest, "concurrent")
					}
					return fail
				}
				return os.Rename(from, to)
			}
			err := replaceBuild(stage, dest, before, rename)
			if !errors.Is(err, fail) {
				t.Fatalf("expected publication failure, got %v", err)
			}
			old := dest
			if occupied {
				old = backup
				if backup == "" || !strings.Contains(err.Error(), backup) {
					t.Fatal("missing backup path", err)
				}
				if current, err := previousBuild(dest, true); err != nil || !other.matches(current) {
					t.Fatal("clobbered intervening output", err)
				}
			} else if _, err := os.Lstat(filepath.Dir(backup)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("backup left after successful recovery", err)
			}
			if got, err := previousBuild(old, true); err != nil || !before.matches(got) {
				t.Fatal("lost previous build", err)
			}
			if got, err := previousBuild(stage, true); err != nil || !candidate.matches(got) {
				t.Fatal("changed candidate", err)
			}
		})
	}
}
