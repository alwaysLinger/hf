package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/hyperf/hf/config"
)

type runtimeDirs struct {
	profile, source, mounted string
}

// run and dev launch the application in its own root. As in the running
// application, follow any link before evaluating a subsequent "..".
func projectRuntimeDirs(root string) (runtimeDirs, error) {
	dirs := runtimeDirs{profile: os.Getenv("HF_CONFIG_DIR"), mounted: os.Getenv("HF_SECRETS_DIR")}
	if dirs.mounted != "" && !filepath.IsAbs(dirs.mounted) {
		return dirs, errors.New("HF_SECRETS_DIR requires an absolute path")
	}
	switch {
	case dirs.profile == "":
		dirs.profile, dirs.source = filepath.Join(root, "config"), "default"
	case filepath.IsAbs(dirs.profile):
		dirs.source = "absolute"
	default:
		// filepath.Join would clean link/.. before the filesystem sees it.
		dirs.profile, dirs.source = root+string(filepath.Separator)+dirs.profile, "project_relative"
	}
	return dirs, nil
}

func loadProjectProfile(root string, mounts ...string) (map[string]any, string, error) {
	dirs, err := projectRuntimeDirs(root)
	if err != nil {
		return nil, "", err
	}
	values, err := config.LoadProfileWithComponents(nil, dirs.profile, os.Getenv("HF_ENV"), os.LookupEnv, mounts...)
	return values, dirs.source, err
}

func runtimeTarget(path string) (string, error) {
	target, err := filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		// A deployment mount may be absent at build time.
		return path, nil
	}
	if err != nil {
		return "", errors.New("cannot resolve runtime directory")
	}
	return target, nil
}

type privateDir struct {
	path, target string
	mounted      bool
}

// Keep conventional locations private even when custom paths are selected.
// A broken, inactive link must not invalidate an unrelated active profile.
func privateRuntimeDirs(root string) ([]privateDir, error) {
	dirs, err := projectRuntimeDirs(root)
	if err != nil {
		return nil, err
	}
	var private []privateDir
	for _, path := range []string{dirs.profile, dirs.mounted, filepath.Join(root, "config"), filepath.Join(root, "secrets")} {
		if path == "" {
			continue
		}
		target, err := runtimeTarget(path)
		if err != nil {
			if path == dirs.profile || path == dirs.mounted {
				return nil, err
			}
			target = path
		}
		private = append(private, privateDir{path, target, path == dirs.mounted})
	}
	return private, nil
}

func containsPath(base, path string) bool {
	rel, err := filepath.Rel(base, path)
	return err == nil && filepath.IsLocal(rel)
}
