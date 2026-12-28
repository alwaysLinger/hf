package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	bundle "github.com/hyperf/hf/src"
	"golang.org/x/mod/module"
)

// Go 1.26–1.28 modfetch.tempFile appends a decimal number below 1e9.
var hfZipTemporary = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.tmp$`)

// hfArchiveBytes observes Go's cache layout for progress display only. File
// sizes cannot authenticate an archive. Go owns all download and checksum decisions.
func hfArchiveBytes(cache, version string) (size int64, cached bool) {
	if !filepath.IsAbs(cache) || !exactHFVersion(version) {
		return 0, false
	}
	escaped, err := module.EscapeVersion(version)
	if err != nil {
		return 0, false
	}
	parts := append([]string{cache, "cache", "download"}, strings.Split(bundle.Framework, "/")...)
	var dir string
	for _, part := range append(parts, "@v") {
		dir = filepath.Join(dir, part)
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			return 0, false
		}
	}
	name := escaped + ".zip"
	path := filepath.Join(dir, name)
	if zip, err := os.Lstat(path); err == nil {
		// Go writes the h1: marker and 44 base64 bytes before publishing the zip.
		hash, err := os.Lstat(path + "hash")
		if zip.Mode().IsRegular() && zip.Size() > 0 && err == nil && hash.Mode().IsRegular() && hash.Size() == 47 {
			return zip.Size(), true
		}
		return 0, false
	} else if !os.IsNotExist(err) {
		return 0, false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, false
	}
	var pending os.DirEntry
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), name)
		if !ok || !hfZipTemporary.MatchString(suffix) || !entry.Type().IsRegular() {
			continue
		}
		if pending != nil { // The Go writer holds a per-version lock. Ambiguous files may be stale.
			return 0, false
		}
		pending = entry
	}
	if pending != nil {
		if info, err := pending.Info(); err == nil && info.Mode().IsRegular() {
			return info.Size(), false
		}
	}
	return 0, false
}
