package skills

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type storeMode uint8

const (
	storeExisting storeMode = iota
	storePreview
	storeCreate
)

// Open one directory at a time. Root confines paths, but by itself allows
// relative symlinks within the root. Require the same real directory both
// before and after opening and perform mutations only on single basenames.
func storeDir(root *os.Root, name string, mode storeMode) (*os.Root, error) {
	info, err := root.Lstat(name)
	if mode != storeExisting && errors.Is(err, fs.ErrNotExist) {
		if err = storeWritable(root); err != nil {
			return nil, err
		}
		if mode == storePreview {
			return nil, fs.ErrNotExist
		}
		if err = root.Mkdir(name, 0755); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		if err = syncStore(root); err != nil {
			return nil, err
		}
		info, err = root.Lstat(name)
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s: expected a directory without links", name)
	}
	sub, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if pinned, e := sub.Stat("."); e != nil || !os.SameFile(info, pinned) {
		sub.Close()
		return nil, fmt.Errorf("%s: directory changed while opening", name)
	}
	return sub, nil
}

func openStore(dir string, mode storeMode) (*os.Root, error) {
	base := filepath.VolumeName(dir) + string(filepath.Separator)
	if !filepath.IsAbs(dir) || dir != filepath.Clean(dir) || dir == base {
		return nil, fmt.Errorf("expected an absolute, clean skills directory: %q", dir)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	for _, component := range strings.Split(strings.TrimPrefix(dir, base), string(filepath.Separator)) {
		next, e := storeDir(root, component, mode)
		root.Close()
		if e != nil {
			return nil, e
		}
		root = next
	}
	return root, nil
}

// Also reject aliases on case-sensitive filesystems so the same project can
// be checked out on a case-insensitive volume without shadowing another skill.
func exactStoreName(dir *os.Root, name string) error {
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	for {
		names, err := f.Readdirnames(256)
		for _, actual := range names {
			if name != actual && strings.EqualFold(actual, name) {
				return fmt.Errorf("%s conflicts with %s", name, actual)
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func storeWritable(dir *os.Root) error {
	info, err := dir.Stat(".")
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0222 == 0 {
		return fmt.Errorf("%s: %w", dir.Name(), fs.ErrPermission)
	}
	return nil
}

func storeParent(root *os.Root, name string, mode storeMode) (*os.Root, error) {
	current, err := root.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	if parent := path.Dir(name); parent != "." {
		for _, part := range strings.Split(parent, "/") {
			if err = exactStoreName(current, part); err != nil {
				current.Close()
				return nil, err
			}
			next, e := storeDir(current, part, mode)
			current.Close()
			if e != nil {
				return nil, e
			}
			current = next
		}
	}
	if err = exactStoreName(current, path.Base(name)); err != nil {
		current.Close()
		return nil, err
	}
	return current, nil
}

func readStoreFile(parent *os.Root, base string, maxSize int) ([]byte, error) {
	info, err := parent.Lstat(base)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 != 0 || info.Size() > int64(maxSize) {
		return nil, fmt.Errorf("not a regular, non-executable file within size limits: %s", base)
	}
	file, err := parent.Open(base)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	got, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, got) || !singleLink(file, got) {
		return nil, fmt.Errorf("linked or replaced file: %s", base)
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(maxSize)+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != info.Size() {
		return nil, fmt.Errorf("file changed while reading: %s", base)
	}
	return data, nil
}

func storeRead(root *os.Root, name string) ([]byte, error) {
	parent, err := storeParent(root, name, storeExisting)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	limit := MaxFile
	if name == backupName {
		limit = 2 * MaxBytes
	}
	if name == journalName || name == cleanupName {
		limit = MaxBytes
	}
	return readStoreFile(parent, path.Base(name), limit)
}

func writeStoreFile(parent *os.Root, base string, data []byte, mode fs.FileMode) error {
	f, err := parent.OpenFile(base, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}
