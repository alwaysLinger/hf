package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	bundle "github.com/hyperf/hf/src"
)

// Check even missing cache paths through their nearest existing ancestor.
func outsideProject(root, path string) bool {
	if path == "" {
		return true
	}
	if !filepath.IsAbs(path) {
		return false
	}
	for {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			rel, err := filepath.Rel(root, resolved)
			return err == nil && !filepath.IsLocal(rel)
		}
		parent := filepath.Dir(path)
		if !errors.Is(err, os.ErrNotExist) || parent == path {
			return false
		}
		path = parent
	}
}

// Keep the owner alive to clean up when the terminal interrupts a Go query.
// The child is in the same foreground group and receives Ctrl+C directly.
func withPlanTemp(root string, run func(context.Context, string) error) (err error) {
	if !outsideProject(root, os.TempDir()) {
		return diagnostic("unsafe_temp", "Temporary files must be outside the application.", "Choose a separate system temporary directory.", nil)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := os.MkdirTemp("", "hf-preview-*")
	if err != nil {
		return err
	}
	defer func() {
		if e := os.RemoveAll(dir); e != nil {
			err = diagnostic("preview_cleanup", "Cannot remove the private preview directory.", "Check the system temporary directory for hf-preview-* before retrying.", nil)
		} else if ctx.Err() != nil {
			err = diagnostic("preview_interrupted", "Preview interrupted.", "Retry the preview when ready.", nil)
		}
	}()
	return run(ctx, dir)
}

// Retain arbitrary build assets (including go:embed inputs) outside the
// application runtime directories. Do not guess from filename extensions.
func privateInputs(root string) (map[string]bool, error) {
	skip := map[string]bool{"config": true, "secrets": true}
	for _, key := range []string{"HF_CONFIG_DIR", "HF_SECRETS_DIR"} {
		path := os.Getenv(key)
		if path == "" {
			continue
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			path = resolved
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) {
			if rel == "." {
				return nil, diagnostic("unsafe_config", "Runtime files overlap the project root.", "Use a separate configuration and secrets directory.", nil)
			}
			skip[rel] = true
		}
	}
	return skip, nil
}

// Walk only regular files. Never follow a project symlink into the original
// project or outside it. A private copy has no hard links to source files.
func projectFiles(root, dest string) (map[string]string, error) {
	files := map[string]string{}
	var skip map[string]bool
	if dest != "" {
		var err error
		skip, err = privateInputs(root)
		if err != nil {
			return nil, err
		}
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == ".git" || rel == "dist" || skip[rel] || dest != "" && (d.Name() == ".env" || strings.HasPrefix(d.Name(), ".env.")) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if dest != "" {
				return os.Mkdir(filepath.Join(dest, rel), 0700)
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return diagnostic("unsupported_file", "The preview contains a symlink or special file.", "Use a copy with ordinary source files.", nil)
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		var out io.Writer = h
		if dest != "" {
			copy, err := os.OpenFile(filepath.Join(dest, rel), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			defer copy.Close()
			out = io.MultiWriter(h, copy)
		}
		if _, err = io.Copy(out, f); err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(h.Sum(nil))
		return nil
	})
	return files, err
}

func (p *changePlan) upgrade(root string) error {
	p.Target = cliVersion()
	p.Notes = append(p.Notes, "The reference is the installed hf build. No remote version lookup or dependency update was performed.")
	if p.Framework.Legacy {
		p.Notes = append(p.Notes, "Migrate legacy imports, require and replace directives together to "+bundle.Framework+" in a copy.")
		p.Notes = append(p.Notes, "Check framework/go.mod for bundled projects. Run hf weave for each package with generated wrappers before hf generate. Verify go list -m all no longer includes the old module.")
	}
	switch p.Framework.Kind {
	case "bundled":
		// Only files shipped in the minimal runtime are known to be required.
		// Compare optional sources if present, without guessing the preset.
		if err := withPlanTemp(root, func(_ context.Context, work string) error {
			return p.compareRuntime(root, work)
		}); err != nil {
			return err
		}
		p.Notes = append(p.Notes, "Compare framework/ with a new application using the original preset. Missing files are relative to the current minimal runtime. Differences can be local edits or an older runtime. Original version and preset-specific dependencies are unknown.")
	case "pinned":
		p.Notes = append(p.Notes, "Review the declared requirement against a verified target version. The resolved dependency graph and compatibility are unknown.")
	case "local-replacement":
		p.Notes = append(p.Notes, "A local replace overrides the requirement. Its version and local edits are unknown. Review and back up that checkout separately. For ./framework, check that framework/go.mod exists and declares the expected module.")
	case "module-replacement":
		p.Notes = append(p.Notes, "A module replace overrides the requirement. Review the replacement source and compatibility before selecting a target.")
	}
	p.Notes = append(p.Notes, "Back up dependencies and configuration. Verify command and assembly changes in a copy with hf generate, hf check and go test ./...")
	return nil
}

func (p *changePlan) compareRuntime(root, work string) error {
	reference := filepath.Join(work, "reference")
	if err := bundle.CreateProject(reference, "example.org/preview", bundle.ProjectOptions{With: []string{"database", "cache", "schedule", "sentry"}}); err != nil {
		return err
	}
	local, err := projectFiles(filepath.Join(root, "framework"), "")
	if err != nil {
		return err
	}
	current, err := projectFiles(filepath.Join(reference, "framework"), "")
	if err != nil {
		return err
	}
	minimal := filepath.Join(work, "minimal")
	if err = bundle.CreateProject(minimal, "example.org/minimal", bundle.ProjectOptions{Preset: "minimal"}); err != nil {
		return err
	}
	required, err := projectFiles(filepath.Join(minimal, "framework"), "")
	if err != nil {
		return err
	}
	for _, name := range orderedKeys(local, required) {
		if !strings.HasPrefix(name, "src/") && name != "LICENSE.hyperf" {
			continue
		}
		if _, ok := local[name]; !ok {
			p.add("runtime", "framework/"+name, "missing")
		} else if _, ok := current[name]; !ok {
			p.add("runtime", "framework/"+name, "local-only")
		} else if local[name] != current[name] {
			p.add("runtime", "framework/"+name, "differs")
		}
	}
	return nil
}
