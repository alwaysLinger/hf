package compiler

import (
	"errors"
	"fmt"
	"go/constant"
	"go/types"

	"github.com/hyperf/hyperf-go/src/config"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

type moduleInfo struct {
	Path, Version string
	Replace       *moduleInfo
}

func (m *moduleInfo) version() string {
	if m == nil {
		return ""
	}
	if m.Replace != nil {
		if m.Replace.Path != m.Path {
			return ""
		}
		return m.Replace.Version
	}
	return m.Version
}

// ComponentInfo is compiled from constants, without running a component.
// The template is deliberately excluded from the generated manifest.
type ComponentInfo struct {
	Version, Framework, Min, Before string
	Mount, Template                 string
}

func metadata(pkg *types.Package, name string) (string, error) {
	obj := pkg.Scope().Lookup(name)
	if obj == nil {
		return "", nil
	}
	c, ok := obj.(*types.Const)
	if !ok || c.Val().Kind() != constant.String || constant.StringVal(c.Val()) == "" {
		return "", fmt.Errorf("%s must be a nonempty string constant", name)
	}
	return constant.StringVal(c.Val()), nil
}

func describeComponent(pkg *types.Package, version, framework, mount string) (ComponentInfo, error) {
	info := ComponentInfo{Version: version, Framework: framework}
	var err error
	if info.Min, err = metadata(pkg, "HFMinVersion"); err != nil {
		return info, err
	}
	if info.Before, err = metadata(pkg, "HFBeforeVersion"); err != nil {
		return info, err
	}
	if err := info.checkVersion(); err != nil {
		return info, err
	}
	if info.Template, err = metadata(pkg, "HFConfigTemplate"); err != nil {
		return info, err
	}
	if info.Template != "" {
		if _, err := config.ParseProfile([]byte(info.Template)); err != nil {
			return info, fmt.Errorf("invalid HFConfigTemplate: %w", err)
		}
		if err := config.CheckMounts(mount); err != nil {
			return info, err
		}
		info.Mount = mount
	}
	return info, nil
}

func (i ComponentInfo) checkVersion() error {
	if i.Min == "" && i.Before == "" {
		return nil
	}
	for _, v := range []string{i.Min, i.Before} {
		if v != "" && module.CanonicalVersion(v) != v {
			return errors.New("expected canonical framework version bounds")
		}
	}
	if i.Min != "" && i.Before != "" && semver.Compare(i.Min, i.Before) >= 0 {
		return errors.New("empty framework version range")
	}
	if !semver.IsValid(i.Framework) {
		return errors.New("component requires a verifiable framework version; use a pinned module")
	}
	if (i.Min != "" && semver.Compare(i.Framework, i.Min) < 0) ||
		(i.Before != "" && semver.Compare(i.Framework, i.Before) >= 0) {
		return fmt.Errorf("incompatible framework %s (min=%s before=%s)", i.Framework, i.Min, i.Before)
	}
	return nil
}

func (p *Plan) ComponentMounts() []string {
	var mounts []string
	for _, id := range p.Components {
		if mount := p.Catalog[id].Mount; mount != "" {
			mounts = append(mounts, mount)
		}
	}
	return mounts
}

func (p *Plan) validateCatalog() error {
	mounts := p.ComponentMounts()
	if len(mounts) > 0 && p.UsesProfile() && p.loaded[core+"config"].Scope().Lookup("LoadProfileWithComponents") == nil {
		return errors.New("component templates require a runtime with config.LoadProfileWithComponents")
	}
	return config.CheckMounts(mounts...)
}
