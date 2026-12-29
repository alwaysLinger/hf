//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func hfFiles(t *testing.T) (path, next, backup string) {
	t.Helper()
	dir := t.TempDir()
	path = filepath.Join(dir, "hf")
	next = filepath.Join(t.TempDir(), "hf")
	for file, text := range map[string]string{path: "current", next: "candidate"} {
		if err := os.WriteFile(file, []byte(text), 0700); err != nil {
			t.Fatal(err)
		}
	}
	return path, next, filepath.Join(dir, ".hf.previous")
}

func requireHFFile(t *testing.T, file, want string) {
	t.Helper()
	if got, err := os.ReadFile(file); err != nil || string(got) != want {
		t.Fatalf("%s: got %q, %v; want %q", file, got, err, want)
	}
}

func hfFileInfo(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestUpdateKeepLateBackup(t *testing.T) {
	for _, existing := range []bool{false, true} {
		staged, _, backup := hfFiles(t)
		var prior os.FileInfo
		if existing {
			if err := os.WriteFile(backup, []byte("trusted"), 0700); err != nil {
				t.Fatal(err)
			}
			prior = hfFileInfo(t, backup)
			if err := os.Rename(backup, backup+".saved"); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(backup, []byte("unrelated"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := saveHFBackup(staged, backup, prior); err == nil {
			t.Errorf("overwrote late backup (had prior backup: %t)", existing)
			continue
		}
		requireHFFile(t, backup, "unrelated")
		requireHFFile(t, staged, "current")
	}
}

func TestUpdateReplaceAndRollback(t *testing.T) {
	path, next, backup := hfFiles(t)
	initial := hfFileInfo(t, path)
	ctx := t.Context()
	verify := func(file string) error {
		requireHFFile(t, file, "candidate")
		requireHFFile(t, backup, "current")
		// The lock must still apply after the executable's inode has changed.
		if err := replaceHF(ctx, path, "", hfFileInfo(t, path), func(string) error { return nil }); err == nil {
			t.Fatal("allowed concurrent rollback during self-check")
		}
		return nil
	}
	if err := replaceHF(ctx, path, "", initial, verify); err == nil {
		t.Fatal("rollback succeeded without a backup")
	}
	if err := replaceHF(ctx, path, next, initial, verify); err != nil {
		t.Fatal(err)
	}
	requireHFFile(t, path, "candidate")
	requireHFFile(t, backup, "current")
	var checks []string
	if err := replaceHF(ctx, path, "", hfFileInfo(t, path), func(file string) error {
		checks = append(checks, file)
		requireHFFile(t, file, "current")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(checks) != 2 || checks[0] != backup || checks[1] != path {
		t.Fatal("missing rollback checks", checks)
	}
	requireHFFile(t, path, "current")
	requireHFFile(t, backup, "candidate")
}

func TestUpdateReplaceFailure(t *testing.T) {
	previous := buildUpdateCLI(t, t.TempDir(), "v1.0.0")
	for _, failure := range []string{"cancel before", "cancel after", "self-check", "backup check", "rollback check"} {
		t.Run(failure, func(t *testing.T) {
			path, next, backup := hfFiles(t)
			if err := os.Link(previous, backup); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := errors.New("unhealthy")
			switch failure {
			case "cancel before":
				cancel()
				fallthrough
			case "cancel after":
				want = context.Canceled
			case "backup check", "rollback check":
				next = ""
			}
			err := replaceHF(ctx, path, next, hfFileInfo(t, path), func(file string) error {
				if failure == "cancel before" {
					t.Fatal("canceled operation reached verification")
				}
				if failure == "cancel after" {
					cancel()
					return nil
				}
				if failure == "rollback check" && file == backup {
					return nil
				}
				return want
			})
			if !errors.Is(err, want) {
				t.Fatal(err)
			}
			requireHFFile(t, path, "current")
			if !os.SameFile(hfFileInfo(t, previous), hfFileInfo(t, backup)) {
				t.Fatal("lost the previous backup")
			}
			if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 2 {
				t.Fatal("leftover update files", entries, err)
			}
		})
	}
}

func TestUpdateReplaceUntrustedPaths(t *testing.T) {
	for _, target := range []string{"hf", "candidate", "backup", "writable file", "writable directory", "hardlinked backup", "replaced executable"} {
		t.Run(target, func(t *testing.T) {
			path, next, backup := hfFiles(t)
			original := hfFileInfo(t, path)
			switch target {
			case "hardlinked backup":
				if err := os.Link(path, backup); err != nil {
					t.Fatal(err)
				}
			case "replaced executable":
				// Another installer finished while this process was building.
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("current"), 0700); err != nil {
					t.Fatal(err)
				}
			case "writable file":
				if err := os.Chmod(path, 0777); err != nil {
					t.Fatal(err)
				}
			case "writable directory":
				if err := os.Chmod(filepath.Dir(path), 0777); err != nil {
					t.Fatal(err)
				}
			default:
				file := map[string]string{"hf": path, "candidate": next, "backup": backup}[target]
				if file != backup {
					if err := os.Rename(file, file+".original"); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(file+".original", file); err != nil {
					t.Fatal(err)
				}
			}
			if err := replaceHF(t.Context(), path, next, original, func(string) error { return nil }); err == nil {
				t.Fatal("accepted unsafe path")
			}
			requireHFFile(t, path, "current")
			requireHFFile(t, next, "candidate")
			if target == "hardlinked backup" && !os.SameFile(original, hfFileInfo(t, backup)) {
				t.Fatal("changed hardlinked backup")
			}
		})
	}
}
