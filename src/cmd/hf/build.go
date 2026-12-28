package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hyperf/hf/src/internal/compiler"
)

// buildProject publishes the executable and its checksum together. Config and
// credentials stay outside the artifact. No application code is run here.
func buildProject(args []string) error {
	dir := "."
	if len(args) > 1 || len(args) == 1 && (args[0] == "" || strings.HasPrefix(args[0], "-")) {
		return errors.New(usage)
	}
	if len(args) == 1 {
		dir = args[0]
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	dest := filepath.Join(root, "dist")
	if err := checkBuildDestination(dest); err != nil {
		return err
	}
	plan, err := checkedBuildPlan(root)
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(root, ".hf-build-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	app := filepath.Join(stage, "app")
	if err := buildExecutable(root, app, plan); err != nil {
		return err
	}

	f, err := os.Open(app)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, copyErr := io.Copy(h, f)
	if err := errors.Join(copyErr, f.Close()); err != nil {
		return err
	}
	sums := fmt.Sprintf("%x  app\n", h.Sum(nil))
	if err := os.WriteFile(filepath.Join(stage, "SHA256SUMS"), []byte(sums), 0644); err != nil {
		return err
	}
	if err := checkBuildDestination(dest); err != nil {
		return err
	}
	if err := os.Rename(stage, dest); err != nil {
		return err
	}
	fmt.Println(dest)
	return nil
}

func checkBuildDestination(dest string) error {
	_, err := os.Lstat(dest)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("refusing to overwrite existing %s", dest)
}

// A non-main package would build an archive. Also refuse Go embed patterns
// that would silently compile the project's runtime config into the binary.
func checkBuildInputs(root string) error {
	b, err := goOutput(root, "list", "-mod=readonly", "-deps", "-json=DepOnly,Name,Dir,EmbedFiles", ".")
	if err != nil {
		return err
	}
	secrets := os.Getenv("HF_SECRETS_DIR")
	if secrets != "" {
		if !filepath.IsAbs(secrets) {
			return errors.New("hf build: HF_SECRETS_DIR requires an absolute path")
		}
		if resolved, err := filepath.EvalSymlinks(secrets); err == nil {
			secrets = resolved
		} else if !os.IsNotExist(err) {
			return errors.New("hf build: cannot check mounted secret path")
		}
	}
	main := false
	dec := json.NewDecoder(bytes.NewReader(b))
	for dec.More() {
		var pkg struct {
			DepOnly    bool
			Name, Dir  string
			EmbedFiles []string
		}
		if err := dec.Decode(&pkg); err != nil {
			return err
		}
		if !pkg.DepOnly && pkg.Name == "main" {
			main = true
		}
		for _, file := range pkg.EmbedFiles {
			full := filepath.Join(pkg.Dir, file)
			if secrets != "" {
				if part, err := filepath.Rel(secrets, full); err == nil && filepath.IsLocal(part) {
					return errors.New("hf build: mounted secrets must not be embedded")
				}
			}
			rel, err := filepath.Rel(root, full)
			if err != nil || !filepath.IsLocal(rel) {
				continue
			}
			base := filepath.Base(rel)
			if strings.HasPrefix(filepath.ToSlash(rel), "config/") || strings.HasPrefix(filepath.ToSlash(rel), "secrets/") || base == ".env" || strings.HasPrefix(base, ".env.") {
				return errors.New("hf build: runtime configuration must not be embedded")
			}
		}
	}
	if !main {
		return errors.New("hf build: expected a main package in the project root")
	}
	return nil
}

func checkedBuildPlan(root string) (*compiler.Plan, error) {
	plan, err := compiler.Generate(root, true)
	if err != nil {
		return nil, fmt.Errorf("check assembly before build: %w\nFor stale assembly, run hf generate %q.", err, root)
	}
	if err := checkBuildInputs(root); err != nil {
		return nil, err
	}
	return plan, nil
}
