package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hyperf/hf"
	"github.com/hyperf/hf/internal/compiler"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

var (
	errReplacedComponent = errors.New("requested component version unavailable or replaced")
	errFrameworkChange   = errors.New("component would change the application's framework version")
)

func installTarget(value string) (string, string, error) {
	id, version, ok := strings.Cut(value, "@")
	if !ok || version == "" || module.CanonicalVersion(version) != version ||
		module.CheckImportPath(id) != nil || !strings.Contains(strings.Split(id, "/")[0], ".") ||
		strings.Contains(id, "...") || id == hf.Framework || strings.HasPrefix(id, hf.Framework+"/") {
		return "", "", errors.New("expected third-party import path and exact version, e.g. example.org/audit@v1.2.3")
	}
	return id, version, nil
}

type dependencyFile struct {
	data   []byte
	mode   os.FileMode
	exists bool
}

func readDependency(path string) (dependencyFile, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return dependencyFile{}, nil
	}
	if err != nil || !fi.Mode().IsRegular() {
		return dependencyFile{}, fmt.Errorf("expected regular file %s", filepath.Base(path))
	}
	data, err := os.ReadFile(path)
	return dependencyFile{data, fi.Mode().Perm(), true}, err
}

// Change only snapshots still owned by this invocation, including on rollback.
func swapDependency(path string, before, after dependencyFile) error {
	current, err := readDependency(path)
	if err != nil {
		return err
	}
	if current.exists != before.exists || current.mode != before.mode || !bytes.Equal(current.data, before.data) {
		return fmt.Errorf("concurrent change to %s", filepath.Base(path))
	}
	if current.exists == after.exists && bytes.Equal(current.data, after.data) {
		return nil
	}
	if !after.exists {
		return os.Remove(path)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hf-dependency-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(after.data); err == nil {
		err = tmp.Chmod(after.mode)
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if !before.exists {
		return os.Link(tmp.Name(), path)
	}
	return os.Rename(tmp.Name(), path)
}

func frameworkPin(data []byte) (string, error) {
	f, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return "", errors.New("invalid application go.mod")
	}
	for _, dep := range f.Require {
		if dep.Mod.Path == hf.Framework {
			return dep.Mod.Version, nil
		}
	}
	return "", errors.New("install requires a consumer module with a framework dependency")
}

// installComponent operates on a single consumer module. Go resolves the
// requested package in an alternate modfile before changing project files.
func installComponent(root, id, version string) (plan *compiler.Plan, err error) {
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	for _, pair := range [][2]string{{"GOWORK", "off"}, {"GOTOOLCHAIN", "local"}} {
		key := pair[0]
		old, set := os.LookupEnv(key)
		if err := os.Setenv(key, pair[1]); err != nil {
			return nil, err
		}
		defer func() {
			if set {
				os.Setenv(key, old)
			} else {
				os.Unsetenv(key)
			}
		}()
	}
	work, err := os.MkdirTemp(root, ".hf-install-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	names := []string{"go.mod", "go.sum"}
	var original, updated [2]dependencyFile
	for i, name := range names {
		original[i], err = readDependency(filepath.Join(root, name))
		if err != nil {
			return nil, err
		}
		if original[i].exists {
			if err := os.WriteFile(filepath.Join(work, name), original[i].data, 0600); err != nil {
				return nil, err
			}
		}
	}
	pin, err := frameworkPin(original[0].data)
	if err != nil {
		return nil, err
	}
	mod := "-modfile=" + filepath.Join(work, "go.mod")
	if _, err := goOutput(root, "get", mod, id+"@"+version); err != nil {
		return nil, fmt.Errorf("cannot resolve %s@%s: check module access and dependencies", id, version)
	}
	raw, err := goOutput(root, "list", mod, "-mod=readonly", "-json=Module,ImportPath", id)
	if err != nil {
		return nil, fmt.Errorf("cannot load %s at requested version", id)
	}
	var pkg struct {
		ImportPath string
		Module     *struct {
			Version string
			Replace json.RawMessage
		}
	}
	if json.Unmarshal(raw, &pkg) != nil || pkg.Module == nil || pkg.ImportPath != id ||
		pkg.Module.Version != version || len(pkg.Module.Replace) != 0 {
		return nil, errReplacedComponent
	}
	for i, name := range names {
		updated[i], err = readDependency(filepath.Join(work, name))
		if err != nil {
			return nil, err
		}
		if updated[i].exists {
			updated[i].mode = 0644
			if original[i].exists {
				updated[i].mode = original[i].mode
			}
		}
	}
	if selected, err := frameworkPin(updated[0].data); err != nil || selected != pin {
		return nil, errFrameworkChange
	}
	for i, name := range names {
		path := filepath.Join(root, name)
		if err = swapDependency(path, original[i], updated[i]); err != nil {
			return nil, err
		}
		defer func() {
			if err != nil {
				err = errors.Join(err, swapDependency(path, updated[i], original[i]))
			}
		}()
	}
	return compiler.Generate(root, false)
}
