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

	internalaop "github.com/hyperf/hf/src/internal/aop"
	"github.com/hyperf/hf/src/internal/compiler"
)

func buildProject(args []string) error {
	return projectCommand("build", args, (*projectOutput).build)
}

// Publish the executable and its checksum together. Config and credentials
// stay outside the artifact. No application code is run here.
func (o *projectOutput) build(args []string) error {
	var dir string
	force := false
	for _, arg := range args {
		switch {
		case (arg == "--force" || arg == "-f") && !force:
			force = true
		case arg != "" && !strings.HasPrefix(arg, "-") && dir == "":
			dir = arg
		default:
			return o.invalidArguments(errors.New(usage))
		}
	}
	if dir == "" {
		dir = "."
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
	previous, err := previousBuild(dest, force)
	if err != nil {
		return err
	}
	plan, inputs, err := checkedBuildPlan(root, previous != nil)
	if err != nil {
		return err
	}
	defer inputs.Close()
	stage, err := os.MkdirTemp(root, ".hf-build-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	app := filepath.Join(stage, "app")
	if err := buildExecutable(root, app, plan, inputs); err != nil {
		return diagnostic("build_failed", "Could not compile the application.", "Check the application sources and Go build flags.", err)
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
	checksum := fmt.Sprintf("%x", h.Sum(nil))
	sums := checksum + "  app\n"
	if err := os.WriteFile(filepath.Join(stage, "SHA256SUMS"), []byte(sums), 0644); err != nil {
		return err
	}
	if err := publishBuild(stage, dest, previous); err != nil {
		return err
	}
	o.data = struct {
		Dir    string `json:"dir"`
		SHA256 string `json:"sha256"`
	}{dest, checksum}
	_, err = fmt.Fprintln(o.text, dest)
	return err
}

func checkBuildDestination(dest string) error {
	_, err := os.Lstat(dest)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return destinationExists(fmt.Errorf("refusing to overwrite existing %s", dest))
}

// Keep one dependency graph for validation, application help and compilation.
type buildInputs struct {
	*internalaop.Overlay
	usesAOP bool
}

func checkBuildInputs(root string, replacing bool) (*buildInputs, error) {
	o, err := internalaop.NewOverlay(root, []string{"-mod=readonly"})
	if err != nil {
		return nil, err
	}
	flags, err := o.Flags([]string{"-mod=readonly"})
	if err != nil {
		o.Close()
		return nil, err
	}
	used, err := validateBuildInputs(root, replacing, len(o.Replace) > 0, flags)
	if err == nil && used {
		err = internalaop.Check(root, flags, ".")
	}
	if err != nil {
		o.Close()
		return nil, err
	}
	return &buildInputs{o, used}, nil
}

// A non-main package would build an archive. Also refuse Go embed patterns
// that would silently compile the project's runtime config into the binary.
func validateBuildInputs(root string, replacing, usesAOP bool, flags []string) (bool, error) {
	args := append([]string{"list", "-deps", "-json=DepOnly,ImportPath,Name,Dir,EmbedFiles,GoFiles,CgoFiles,Module"}, flags...)
	b, err := goOutput(root, append(args, ".")...)
	if err != nil {
		return false, err
	}
	secrets := os.Getenv("HF_SECRETS_DIR")
	if secrets != "" {
		if !filepath.IsAbs(secrets) {
			return false, errors.New("hf build: HF_SECRETS_DIR requires an absolute path")
		}
		if resolved, err := filepath.EvalSymlinks(secrets); err == nil {
			secrets = resolved
		} else if !os.IsNotExist(err) {
			return false, errors.New("hf build: cannot check mounted secret path")
		}
	}
	main := false
	dec := json.NewDecoder(bytes.NewReader(b))
	for dec.More() {
		var pkg struct {
			DepOnly    bool
			ImportPath string
			Name, Dir  string
			EmbedFiles []string
			GoFiles    []string
			CgoFiles   []string
			Module     *struct{ Main bool }
		}
		if err := dec.Decode(&pkg); err != nil {
			return false, err
		}
		if !pkg.DepOnly && pkg.Name == "main" {
			main = true
		}
		if pkg.ImportPath == internalaop.RuntimePath {
			usesAOP = true
		} else if !usesAOP && pkg.Module != nil && pkg.Module.Main {
			for _, list := range [][]string{pkg.GoFiles, pkg.CgoFiles} {
				for _, name := range list {
					data, err := os.ReadFile(filepath.Join(pkg.Dir, name))
					if err != nil {
						return false, err
					}
					if internalaop.HasDirective(data) {
						usesAOP = true
						break
					}
				}
				if usesAOP {
					break
				}
			}
		}
		for _, file := range pkg.EmbedFiles {
			full := filepath.Join(pkg.Dir, file)
			if secrets != "" {
				if part, err := filepath.Rel(secrets, full); err == nil && filepath.IsLocal(part) {
					return false, errors.New("hf build: mounted secrets must not be embedded")
				}
			}
			rel, err := filepath.Rel(root, full)
			if err != nil || !filepath.IsLocal(rel) {
				continue
			}
			if replacing && strings.HasPrefix(filepath.ToSlash(rel), "dist/") {
				return false, errors.New("hf build: previous dist artifacts must not be embedded")
			}
			base := filepath.Base(rel)
			if strings.HasPrefix(filepath.ToSlash(rel), "config/") || strings.HasPrefix(filepath.ToSlash(rel), "secrets/") || base == ".env" || strings.HasPrefix(base, ".env.") {
				return false, errors.New("hf build: runtime configuration must not be embedded")
			}
		}
	}
	if !main {
		return false, errors.New("hf build: expected a main package in the project root")
	}
	return usesAOP, nil
}

func checkedBuildPlan(root string, replacing bool) (*compiler.Plan, *buildInputs, error) {
	plan, err := compiler.Generate(root, true)
	if err != nil {
		return nil, nil, assemblyFailure(fmt.Errorf("check assembly before build: %w\nFor stale assembly, run hf generate %q.", err, root))
	}
	inputs, err := checkBuildInputs(root, replacing)
	if err != nil {
		return nil, nil, diagnostic("invalid_build_inputs", "Build input validation failed.", "Check the main package and keep configuration, secrets and previous artifacts out of embedded files.", err)
	}
	return plan, inputs, nil
}
