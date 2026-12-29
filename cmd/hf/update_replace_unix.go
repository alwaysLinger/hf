//go:build linux || darwin

package main

import (
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// An offline rollback runs the backup, so both the file and its parent
// must be controlled by the caller. Lstat deliberately rejects symlinks.
func hfOwned(path string, directory bool) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	mode := info.Mode()
	if int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() ||
		mode&(0022|os.ModeSetuid|os.ModeSetgid) != 0 || mode&0100 == 0 ||
		(directory && (!mode.IsDir() || mode&0200 == 0)) || (!directory && !mode.IsRegular()) {
		return nil, fmt.Errorf("unsafe or inaccessible hf installation: %s", path)
	}
	return info, nil
}

func checkHFPath(path string) error {
	if _, err := hfOwned(filepath.Dir(path), true); err != nil {
		return err
	}
	if _, err := hfOwned(path, false); err != nil {
		return err
	}
	backup := filepath.Join(filepath.Dir(path), ".hf.previous")
	if _, err := hfOwned(backup, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("%w; %w", err, errUnsafeHFBackup)
	}
	return checkHFBackup(backup)
}

func checkHFBackup(backup string) error {
	info, err := buildinfo.ReadFile(backup)
	if err == nil {
		p := updateProgress{}
		if p.matchesHF(info, "") {
			return nil
		}
		// Recognize the previous entry only for diagnostics. Never execute it.
		if p.matchesHFEntry(info, legacyHFPackage, "") {
			return fmt.Errorf("%w at %q (%s) cannot be used for rollback. "+
				"Inspect it with go version -m. If trusted, move it to an unused location and retry hf update",
				errLegacyHFBackup, backup, legacyHFPackage)
		}
	}
	return fmt.Errorf("unrecognized hf backup: %s; %w", backup, errUnsafeHFBackup)
}

func hfUnchanged(path string, original os.FileInfo) bool {
	now, err := hfOwned(path, false)
	return err == nil && os.SameFile(now, original)
}

func saveHFBackup(staged, backup string, prior os.FileInfo) error {
	// A different installer may not honor the directory lock. Never overwrite
	// a file that appeared while staging the first backup.
	if prior == nil {
		return os.Link(staged, backup)
	}
	if !hfUnchanged(backup, prior) {
		return fmt.Errorf("hf backup changed during update: %s", backup)
	}
	return os.Rename(staged, backup)
}

// A directory lock survives both executable renames without leaving a
// permanent lock file. Never remove the live executable before replacement.
func replaceHF(ctx context.Context, path, candidate string, original os.FileInfo, verify func(string) error) error {
	dir := filepath.Dir(path)
	if _, err := hfOwned(dir, true); err != nil {
		return err
	}
	lock, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("cannot lock hf installation for update: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if original == nil || !hfUnchanged(path, original) {
		return errors.New("hf installation changed before update")
	}
	backup := filepath.Join(dir, ".hf.previous")
	prior, err := hfOwned(backup, false)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if prior != nil && os.SameFile(original, prior) {
		return errors.New("hf backup refers to the current executable")
	}
	rollback := candidate == ""
	if rollback {
		if prior == nil {
			return errors.New("no previous hf version to restore")
		}
		if err := verify(backup); err != nil {
			return fmt.Errorf("invalid hf backup: %w", err)
		}
		candidate = backup
	} else if prior != nil {
		// A backup may have appeared or changed while the candidate was built.
		if err := checkHFBackup(backup); err != nil {
			return err
		}
	}
	next, err := hfOwned(candidate, false)
	if err != nil {
		return err
	}
	if os.SameFile(original, next) {
		return errors.New("hf candidate is already installed")
	}

	// Keep the old backup until the new binary has passed its self-check.
	// Stage hard links on the same filesystem, without copying executables.
	stage, err := os.MkdirTemp(dir, ".hf-swap-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	saved, old := filepath.Join(stage, "saved"), filepath.Join(stage, "old")
	if prior != nil {
		if err := os.Link(backup, saved); err != nil {
			return err
		}
	}
	if rollback {
		candidate = filepath.Join(stage, "next")
		if err := os.Link(backup, candidate); err != nil {
			return err
		}
	}
	if err := os.Link(path, old); err != nil {
		return err
	}
	if !hfUnchanged(path, original) || !hfUnchanged(old, original) || !hfUnchanged(candidate, next) ||
		(prior != nil && !hfUnchanged(saved, prior)) {
		return errors.New("hf installation changed during update")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := saveHFBackup(old, backup, prior); err != nil {
		return err
	}
	if err = os.Rename(candidate, path); err == nil {
		err = verify(path)
		if err == nil {
			err = ctx.Err()
		}
		if !hfUnchanged(path, next) || !hfUnchanged(backup, original) {
			return fmt.Errorf("hf installation changed during self-check; inspect %s", backup)
		}
		if err == nil {
			return nil
		}
		if restore := os.Rename(backup, path); restore != nil {
			return errors.Join(err, fmt.Errorf("restore hf manually from %s: %w", backup, restore))
		}
	} else if prior == nil {
		return errors.Join(err, os.Remove(backup))
	}
	if prior != nil {
		return errors.Join(err, os.Rename(saved, backup))
	}
	return err
}
