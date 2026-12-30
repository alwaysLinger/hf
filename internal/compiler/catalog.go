package compiler

import (
	"errors"
	"fmt"
	"go/constant"
	"go/types"

	"github.com/hyperf/hf/config"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

type moduleInfo struct {
	Path, Version, Dir string
	Main               bool
	Replace            *moduleInfo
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
	// ImportedBy records the first marked parent of a transitive component.
	// Explicit registrations have no parent, even when also reached indirectly.
	ImportedBy string
	// Replacement identifies a module proxy replacement, never a filesystem path.
	Replacement string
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

// ComponentVersionError contains only validated module versions, so callers
// can report a conflict without forwarding build output or template values.
type ComponentVersionError struct{ Framework, Min, Before string }

func (e *ComponentVersionError) Error() string {
	if e.Framework == "" {
		return "component requires a verifiable framework version; use a pinned module"
	}
	return fmt.Sprintf("incompatible framework %s (min=%s before=%s)", e.Framework, e.Min, e.Before)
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
		return &ComponentVersionError{"", i.Min, i.Before}
	}
	if (i.Min != "" && semver.Compare(i.Framework, i.Min) < 0) ||
		(i.Before != "" && semver.Compare(i.Framework, i.Before) >= 0) {
		return &ComponentVersionError{i.Framework, i.Min, i.Before}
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
