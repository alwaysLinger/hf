package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hyperf/hyperf-go/src/config"
	"github.com/hyperf/hyperf-go/src/internal/compiler"
)

func reportComponents(plan *compiler.Plan) error {
	for _, id := range plan.Components {
		info := plan.Catalog[id]
		version, framework := info.Version, info.Framework
		if version == "" {
			version = "local"
		}
		if framework == "" {
			framework = "local"
		}
		status := "range=undeclared"
		if info.Min != "" || info.Before != "" {
			status = fmt.Sprintf("compatible min=%s before=%s", info.Min, info.Before)
		}
		fmt.Printf("%s@%s framework=%s %s", id, version, framework, status)
		if info.Mount != "" {
			fmt.Printf(" config=%s", info.Mount)
		}
		fmt.Println()
	}
	fmt.Printf("checked %d components\n", len(plan.Components))
	return nil
}

func publishComponent(root, id string) error {
	plan, err := compiler.Generate(root, true)
	if err != nil {
		return err
	}
	info, found := plan.Catalog[id]
	if !found {
		return fmt.Errorf("component not registered: %s", id)
	}
	if !plan.UsesProfile() || info.Mount == "" {
		return errors.New("publishing requires an application profile and an explicit component template")
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(info.Template), "", "  "); err != nil {
		return errors.New("invalid component template")
	}
	buf.WriteByte('\n')
	if buf.Len() > 1<<20 {
		return errors.New("formatted component template exceeds 1 MiB")
	}
	if err := writeTemplate(root, info.Mount, buf.Bytes()); err != nil {
		return err
	}
	fmt.Println("published", filepath.Join("config", "components", info.Mount+".json"))
	return nil
}

// Link a completed file into place. An existing file, including a modified
// template or a dangling symlink, can never be replaced.
func writeTemplate(root, mount string, data []byte) error {
	if err := config.CheckMounts(mount); err != nil {
		return err
	}
	base := filepath.Join(root, "config")
	if stat, err := os.Lstat(base); err != nil || !stat.IsDir() {
		return errors.New("expected a project config directory")
	}
	dir := filepath.Join(base, "components")
	if err := os.Mkdir(dir, 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if stat, err := os.Lstat(dir); err != nil || !stat.IsDir() {
		return errors.New("expected a project config/components directory")
	}
	f, err := os.CreateTemp(dir, ".hf-publish-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Link(f.Name(), filepath.Join(dir, mount+".json"))
}
