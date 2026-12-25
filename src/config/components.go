package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// CheckMounts rejects invalid, overlapping or reserved configuration paths.
func CheckMounts(mounts ...string) error {
	seen := make(map[string]bool, len(mounts))
	for _, mount := range mounts {
		parts := strings.Split(mount, ".")
		if len(mount) > 180 || len(parts) > profileDepth || seen[mount] {
			return errors.New("config: invalid or duplicate component mount")
		}
		switch parts[0] {
		case "hf_deployment", "dependencies", "http", "shutdown":
			return errors.New("config: reserved component mount")
		}
		for _, part := range parts {
			if !profileKey.MatchString(part) {
				return errors.New("config: invalid component path")
			}
		}
		seen[mount] = true
	}
	for mount := range seen {
		for i := range len(mount) {
			if mount[i] == '.' && seen[mount[:i]] {
				return errors.New("config: overlapping component mounts")
			}
		}
	}
	return nil
}

func loadMounts(root *os.Root, values map[string]any, mounts []string) error {
	if err := CheckMounts(mounts...); err != nil {
		return err
	}
	info, err := root.Lstat("components")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.IsDir() {
		return errors.New("config: expected a components directory")
	}
	dir, err := root.OpenRoot("components")
	if err != nil {
		return errors.New("config: cannot open components directory")
	}
	defer dir.Close()
	for _, mount := range mounts {
		file := mount + ".json"
		if _, err := dir.Lstat(file); errors.Is(err, os.ErrNotExist) {
			continue
		}
		data, err := readProfile(dir, file)
		if err != nil {
			return fmt.Errorf("config: components/%s: %w", file, err)
		}
		parts := strings.Split(mount, ".")
		for i := len(parts) - 1; i >= 0; i-- {
			data = map[string]any{parts[i]: data}
		}
		mergeProfile(values, data)
	}
	return nil
}
