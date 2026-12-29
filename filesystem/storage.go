// Package filesystem offers a small streaming contract for private local
// files and pre-authorized object URLs. Callers close successful Open results.
package filesystem

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

type Storage interface {
	Put(context.Context, string, io.Reader) error
	Open(context.Context, string) (io.ReadCloser, error)
	Remove(context.Context, string) error
}

func validate(ctx context.Context, key string) error {
	if !fs.ValidPath(key) || key == "." || strings.ContainsAny(key, "\\\x00:") {
		return fs.ErrInvalid
	}
	return ctx.Err()
}

type Local struct{ root *os.Root }

// NewLocal requires a trusted, existing directory reserved for application data.
func NewLocal(dir string) (*Local, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &Local{root}, nil
}
func (l *Local) Close() error { return l.root.Close() }
func (l *Local) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := validate(ctx, key); err != nil {
		return nil, err
	}
	f, err := l.root.Open(key)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		if err == nil {
			err = fs.ErrInvalid
		}
		return nil, err
	}
	return f, nil
}
func (l *Local) Remove(ctx context.Context, key string) error {
	if err := validate(ctx, key); err != nil {
		return err
	}
	info, err := l.root.Lstat(key)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fs.ErrInvalid
	}
	return l.root.Remove(key)
}

type reader struct {
	ctx context.Context
	r   io.Reader
}

func (r reader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

// Put writes a sibling temporary file. A failed copy never truncates the old file.
func (l *Local) Put(ctx context.Context, key string, src io.Reader) error {
	if err := validate(ctx, key); err != nil {
		return err
	}
	if src == nil {
		return errors.New("filesystem: missing reader")
	}
	dir := path.Dir(key)
	if err := l.root.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp := path.Join(dir, ".upload-"+rand.Text())
	f, err := l.root.OpenFile(tmp, os.O_EXCL|os.O_WRONLY|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer l.root.Remove(tmp)
	_, err = io.Copy(f, reader{ctx, src})
	if err = errors.Join(err, f.Close(), ctx.Err()); err != nil {
		return err
	}
	return l.root.Rename(tmp, key)
}
