package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
)

// A checksum identifies the contents. File identities also catch another build
// publishing an identical binary while this one is compiling.
type buildSnapshot struct {
	dir, app, sums os.FileInfo
	digest         string
}

func (b *buildSnapshot) matches(next *buildSnapshot) bool {
	return next != nil && b.digest == next.digest && os.SameFile(b.dir, next.dir) &&
		os.SameFile(b.app, next.app) && os.SameFile(b.sums, next.sums)
}

func previousBuild(dest string, force bool) (*buildSnapshot, error) {
	if !force {
		return nil, checkBuildDestination(dest)
	}
	info, err := os.Lstat(dest)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	prior, err := inspectBuild(dest, info)
	if err != nil {
		return nil, diagnostic("destination_exists", "Cannot safely replace dist.", "Keep only the original app and matching SHA256SUMS, or move dist aside.",
			fmt.Errorf("refusing to overwrite %s: %w", dest, err))
	}
	return prior, nil
}

func inspectBuild(path string, info os.FileInfo) (*buildSnapshot, error) {
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("expected a directory, not a link")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	current, err := dir.Stat()
	if err != nil || !os.SameFile(current, info) {
		return nil, errors.New("dist directory changed")
	}
	entries, err := dir.Readdirnames(3)
	if err != nil || len(entries) != 2 || !slices.Contains(entries, "app") || !slices.Contains(entries, "SHA256SUMS") {
		return nil, errors.New("expected only app and SHA256SUMS")
	}
	// Open neither special files (in particular FIFOs) nor symlinks.
	open := func(name string) (*os.File, os.FileInfo, error) {
		before, err := root.Lstat(name)
		if err != nil || !before.Mode().IsRegular() || before.Size() == 0 {
			return nil, nil, fmt.Errorf("expected a regular, nonempty %s", name)
		}
		f, err := root.Open(name)
		if err != nil {
			return nil, nil, err
		}
		actual, err := f.Stat()
		if err != nil || !os.SameFile(before, actual) {
			f.Close()
			return nil, nil, fmt.Errorf("%s changed before opening", name)
		}
		return f, actual, nil
	}
	sums, si, err := open("SHA256SUMS")
	if err != nil {
		return nil, err
	}
	defer sums.Close()
	const suffix = "  app\n"
	raw, err := io.ReadAll(io.LimitReader(sums, 2*sha256.Size+int64(len(suffix))+1))
	if err != nil {
		return nil, err
	}
	app, ai, err := open("app")
	if err != nil {
		return nil, err
	}
	defer app.Close()
	h := sha256.New()
	if _, err = io.Copy(h, app); err != nil {
		return nil, err
	}
	digest := fmt.Sprintf("%x", h.Sum(nil))
	if string(raw) != digest+suffix {
		return nil, errors.New("SHA256SUMS does not match app")
	}
	return &buildSnapshot{info, ai, si, digest}, nil
}

// Serialize just publication, including first builds. A second build may
// finish compiling concurrently, but cannot take over the rollback window.
func publishBuild(stage, dest string, previous *buildSnapshot) error {
	lock := filepath.Join(filepath.Dir(dest), ".hf-build.lock")
	if err := os.Mkdir(lock, 0700); err != nil {
		return diagnostic("build_failed", "Cannot lock the build output.", "Check .hf-build.lock and ensure no other build is publishing.", fmt.Errorf("cannot lock build output: %w", err))
	}
	defer os.Remove(lock)
	if previous == nil {
		if err := checkBuildDestination(dest); err != nil {
			return err
		}
		return os.Rename(stage, dest)
	}
	next, err := previousBuild(dest, true)
	if err != nil {
		return err
	}
	if !previous.matches(next) {
		return destinationExists(errors.New("dist changed during compilation; refusing to overwrite it"))
	}
	return replaceBuild(stage, dest, previous, os.Rename)
}

func replaceBuild(stage, dest string, previous *buildSnapshot, rename func(string, string) error) error {
	// Do not place the old output inside stage: the caller always removes stage.
	holder, err := os.MkdirTemp(filepath.Dir(dest), ".hf-build-previous-*")
	if err != nil {
		return err
	}
	defer os.Remove(holder) // intentionally leave a nonempty backup on failure
	old := filepath.Join(holder, "dist")
	if err = rename(dest, old); err != nil {
		return diagnostic("build_failed", "Could not back up dist.", "Check permissions and open files.", err)
	}
	// Validate the actual directory moved before replacing or discarding it.
	moved, err := previousBuild(old, true)
	if err == nil && !previous.matches(moved) {
		err = errors.New("dist changed during replacement")
	}
	if err == nil {
		err = checkBuildDestination(dest)
	}
	if err == nil {
		err = rename(stage, dest)
	}
	if err != nil {
		restore := checkBuildDestination(dest)
		if restore == nil {
			restore = rename(old, dest)
		}
		if restore != nil {
			return diagnostic("build_failed", "Could not restore the previous build.", "Inspect .hf-build-previous-*/dist before retrying.",
				fmt.Errorf("could not restore dist; previous output retained at %s: %w", old, errors.Join(err, restore)))
		}
		return diagnostic("build_failed", "Could not replace dist. Previous output restored.", "Check permissions and retry.", err)
	}
	// Never recursively remove a directory supplied by the user.
	for _, name := range []string{"app", "SHA256SUMS", ""} {
		if err := os.Remove(filepath.Join(old, name)); err != nil {
			return diagnostic("build_failed", "Published dist but could not remove the backup.", "Inspect .hf-build-previous-*/dist before retrying.", fmt.Errorf("published dist but could not clean up %s: %w", old, err))
		}
	}
	return nil
}
