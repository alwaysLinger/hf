package configcenter

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// File is a local, content-versioned source. Use a trusted path and replace
// the whole file atomically. Content is interpreted by the Center's callback.
type File struct {
	Path string
}

func (f File) Fetch(ctx context.Context) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if f.Path == "" {
		return Snapshot{}, ErrInvalid
	}
	info, err := os.Stat(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return Snapshot{}, ErrNotFound
	}
	if err != nil {
		return Snapshot{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxResponse {
		return Snapshot{}, ErrInvalid
	}
	in, err := os.Open(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return Snapshot{}, ErrNotFound
	}
	if err != nil {
		return Snapshot{}, err
	}
	defer in.Close()
	data, err := io.ReadAll(io.LimitReader(in, maxResponse+1))
	if err != nil {
		return Snapshot{}, err
	}
	if len(data) > maxResponse {
		return Snapshot{}, ErrInvalid
	}
	if err = ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Version: fmt.Sprintf("%x", sha256.Sum256(data)), Data: data}, nil
}

// WriteFile replaces a regular local file using a private temporary file in
// the same directory. It requires atomic rename support from the filesystem.
// The caller coordinates writers and validates the content before publishing.
func WriteFile(path string, data []byte) error {
	if path == "" || len(data) > maxResponse {
		return ErrInvalid
	}
	if s, err := os.Lstat(path); err == nil {
		if !s.Mode().IsRegular() {
			return ErrInvalid
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hf-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
