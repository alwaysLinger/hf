//go:build linux || darwin

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bundle "github.com/hyperf/hf/src"
)

func TestHFArchiveBytes(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "cache [local]*?")
	dir := filepath.Join(cache, "cache", "download", bundle.Framework, "@v")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(version string, size int64, cached bool) {
		t.Helper()
		if got, complete := hfArchiveBytes(cache, version); got != size || complete != cached {
			t.Fatalf("%s: got (%d, %t), want (%d, %t)", version, got, complete, size, cached)
		}
	}
	const version = "v1.2.3"
	for _, name := range []string{"v1.2.30.zip10.tmp", "v1.2.3.ziphash10.tmp", "v1.2.3.zip12.tmp.bak", "v1.2.3.zip.tmp"} {
		write(name, "unrelated")
	}
	check(version, 0, false)
	write(version+".zip42.tmp", "abc")
	check(version, 3, false)
	write(version+".zip42.tmp", "abcdef")
	check(version, 6, false)
	write(version+".zip7.tmp", "stale")
	check(version, 0, false)
	write(version+".zip", "complete")
	check(version, 0, false)
	write(version+".ziphash", "h1:")
	check(version, 0, false)
	write(version+".ziphash", "h1:"+strings.Repeat("A", 43)+"=")
	check(version, 8, true)
	write("v1.2.4-!r!c.1.zip0.tmp", "hello")
	check("v1.2.4-RC.1", 5, false)
	check("../v1.2.3", 0, false)
	if got, cached := hfArchiveBytes("", version); got != 0 || cached {
		t.Fatal("assumed a cache when none was provided")
	}
}

func TestHFArchiveIgnoresLinks(t *testing.T) {
	cache := t.TempDir()
	dir := filepath.Join(cache, "cache", "download", bundle.Framework, "@v")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const version = "v1.2.3"
	target := filepath.Join(cache, "other")
	if err := os.WriteFile(target, []byte("h1:"+strings.Repeat("A", 43)+"="), 0600); err != nil {
		t.Fatal(err)
	}
	zip := filepath.Join(dir, version+".zip")
	for _, name := range []string{zip + "1.tmp", zip + "hash", zip} {
		if err := os.Symlink(target, name); err != nil {
			t.Skip(err)
		}
		if got, cached := hfArchiveBytes(cache, version); got != 0 || cached {
			t.Fatal("followed a symlink", name)
		}
	}
	if err := os.Remove(zip); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zip, []byte("archive"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, cached := hfArchiveBytes(cache, version); got != 0 || cached {
		t.Fatal("followed a checksum symlink")
	}
	if err := os.Remove(zip + "hash"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(target, zip+"hash"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, dir); err != nil {
		t.Fatal(err)
	}
	if got, cached := hfArchiveBytes(cache, version); got != 0 || cached {
		t.Fatal("followed a cache subdirectory symlink")
	}
}
