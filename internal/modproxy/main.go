// Command modproxy creates a temporary, file-backed module proxy for a
// release rehearsal. Its input must be a clean source snapshot. It never
// publishes a tag, contacts an external proxy, or changes the user's go env.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/zip"
)

type sourceFile struct {
	path string
	name string
}

func (f sourceFile) Path() string                 { return f.name }
func (f sourceFile) Lstat() (os.FileInfo, error)  { return os.Lstat(f.path) }
func (f sourceFile) Open() (io.ReadCloser, error) { return os.Open(f.path) }

// x/mod omits Git directories. A linked checkout uses a regular .git file
// containing an absolute local path. Apply the same omission to that file.
func writeModule(w io.Writer, m module.Version, source string) error {
	checked, err := zip.CheckDir(source)
	if err != nil {
		return err
	}
	files := make([]zip.File, 0, len(checked.Valid))
	for _, path := range checked.Valid {
		if strings.EqualFold(filepath.Base(path), ".git") {
			continue
		}
		name, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		files = append(files, sourceFile{path, filepath.ToSlash(name)})
	}
	return zip.Create(w, m, files)
}

func stage(source, dest, version string) error {
	data, err := os.ReadFile(filepath.Join(source, "go.mod"))
	if err != nil {
		return err
	}
	m := module.Version{Path: modfile.ModulePath(data), Version: version}
	if err = module.Check(m.Path, m.Version); err != nil {
		return err
	}
	if module.CanonicalVersion(version) != version {
		return errors.New("expected canonical version")
	}
	path, err := module.EscapePath(m.Path)
	if err != nil {
		return err
	}
	dir := filepath.Join(dest, path, "@v")
	if err = os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	escaped, err := module.EscapeVersion(version)
	if err != nil {
		return err
	}
	prefix := filepath.Join(dir, escaped)
	f, err := os.OpenFile(prefix+".zip", os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	if err = errors.Join(writeModule(f, m, source), f.Close()); err != nil {
		return err
	}
	if _, err = zip.CheckZip(m, prefix+".zip"); err != nil {
		return err
	}
	if err = os.WriteFile(prefix+".mod", data, 0644); err != nil {
		return err
	}
	// The fixed timestamp belongs only to this synthetic, local proxy.
	meta, err := json.Marshal(struct {
		Version string
		Time    time.Time
	}{version, time.Unix(0, 0).UTC()})
	if err != nil {
		return err
	}
	if err = os.WriteFile(prefix+".info", meta, 0644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "list"), []byte(version+"\n"), 0644)
}
func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: modproxy SOURCE PROXY VERSION")
		os.Exit(2)
	}
	source, err := filepath.Abs(os.Args[1])
	if err == nil {
		var dest string
		dest, err = filepath.Abs(os.Args[2])
		if err == nil {
			if dest == source || strings.HasPrefix(dest, source+string(os.PathSeparator)) {
				err = errors.New("proxy must be outside the source tree")
			} else {
				err = stage(source, dest, os.Args[3])
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
