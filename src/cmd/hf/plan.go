package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	bundle "github.com/hyperf/hf/src"
	"github.com/hyperf/hf/src/internal/compiler"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

const previousFramework = "github.com/hyperf/hyperf-go"

type frameworkSource struct {
	Module      string `json:"module"`
	Kind        string `json:"kind"`
	Version     string `json:"version"`
	Replacement string `json:"replacement,omitempty"`
	Legacy      bool   `json:"legacy"`
}

type planChange struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Action string `json:"action"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	Via    string `json:"via,omitempty"`
}

type changePlan struct {
	Framework frameworkSource `json:"framework"`
	Target    string          `json:"target"`
	Changes   []planChange    `json:"changes"`
	Notes     []string        `json:"notes"`
}

func (p *changePlan) add(kind, name, action string) {
	p.Changes = append(p.Changes, planChange{Kind: kind, Name: name, Action: action})
}

func preview(command string, args []string) error {
	plan, err := preparePreview(command, args)
	if slices.Contains(args, "--json") {
		return writeJSONResult(os.Stdout, command, plan, err)
	}
	if err != nil {
		return err
	}
	return plan.writeText(os.Stdout, command)
}

func (p changePlan) writeText(w io.Writer, command string) error {
	var b strings.Builder
	f := p.Framework
	fmt.Fprintf(&b, "%s preview only: %s\nframework %s %s (%s)\n", command, p.Target, f.Module, f.Version, f.Kind)
	if f.Replacement != "" {
		fmt.Fprintln(&b, "replacement", f.Replacement)
	}
	for _, c := range p.Changes {
		fmt.Fprintf(&b, "%s %s %s", c.Kind, c.Action, c.Name)
		if c.Via != "" {
			fmt.Fprint(&b, " via ", c.Via)
		}
		if c.Before != "" || c.After != "" {
			before, after := c.Before, c.After
			if before == "" {
				before = "-"
			}
			if after == "" {
				after = "-"
			}
			fmt.Fprintf(&b, " (%s -> %s)", before, after)
		}
		fmt.Fprintln(&b)
	}
	for _, note := range p.Notes {
		fmt.Fprintln(&b, note)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func preparePreview(command string, args []string) (changePlan, error) {
	var p changePlan
	upgrade := command == "upgrade"
	flag := "--dry-run"
	if upgrade {
		flag = "--plan"
	}
	invalid := diagnostic("invalid_arguments", "Invalid preview arguments.", "Run hf help "+command+" for usage.", nil)
	var positional []string
	for _, arg := range args {
		switch arg {
		case flag, "--json":
		default:
			if arg == "" || strings.HasPrefix(arg, "-") {
				return p, invalid
			}
			positional = append(positional, arg)
		}
	}
	flags := 1
	if slices.Contains(args, "--json") {
		flags++
	}
	if !slices.Contains(args, flag) || len(args) != len(positional)+flags {
		return p, invalid
	}
	var id, version string
	if !upgrade {
		if len(positional) == 0 {
			return p, invalid
		}
		p.Target = positional[0]
		id = p.Target
		positional = positional[1:]
		if command == "component install" {
			var err error
			id, version, err = installTarget(id)
			if err != nil {
				return p, invalid
			}
		} else if module.CheckImportPath(id) != nil || strings.Contains(id, "...") {
			return p, invalid
		}
	}
	dir := "."
	if len(positional) > 1 {
		return p, invalid
	}
	if len(positional) == 1 {
		dir = positional[0]
	}
	root, mod, err := nearestModule(dir)
	if err != nil {
		return p, diagnostic("invalid_project", "Cannot read the nearest Go module.", "Specify the application directory and check go.mod.", nil)
	}
	p.Framework, err = frameworkDependency(root, mod)
	if err != nil {
		return p, err
	}
	if st, err := os.Lstat(filepath.Join(root, "modules")); err != nil || !st.IsDir() {
		return p, diagnostic("invalid_project", "Expected a consumer application.", "Use the module containing go.mod and modules/.", nil)
	}
	p.Changes = []planChange{}
	p.Notes = []string{"Uses go.mod with GOWORK=off. No application files are written."}
	if upgrade {
		err = p.upgrade(root)
	} else if p.Framework.Legacy {
		err = diagnostic("legacy_framework", "Legacy framework dependency.", "Run hf upgrade --plan before changing components.", nil)
	} else {
		err = p.component(root, mod, strings.TrimPrefix(command, "component "), id, version)
	}
	if err != nil {
		return p, planFailure(err)
	}
	return p, nil
}

// Read the declared requirement without invoking go list or contacting a
// proxy. A version-specific replace takes precedence over a wildcard.
func frameworkDependency(root string, mod *modfile.File) (frameworkSource, error) {
	var result frameworkSource
	for _, r := range mod.Require {
		path := r.Mod.Path
		if path != bundle.Framework && path != previousFramework {
			continue
		}
		if result.Module != "" {
			return result, diagnostic("framework_conflict", "Multiple framework requirements.", "Resolve duplicate or mixed module paths first.", nil)
		}
		result = frameworkSource{Module: path, Version: r.Mod.Version, Legacy: path == previousFramework, Kind: "pinned"}
	}
	if result.Module == "" {
		return result, diagnostic("missing_framework", "No HF requirement found.", "Use the HF consumer module, not a framework checkout.", nil)
	}
	replacements := map[module.Version]*modfile.Replace{}
	for _, r := range mod.Replace {
		if previous := replacements[r.Old]; previous != nil && previous.New != r.New {
			return result, diagnostic("framework_conflict", "Conflicting replacements.", "Resolve duplicate replace directives.", nil)
		}
		replacements[r.Old] = r
	}
	match := replacements[module.Version{Path: result.Module, Version: result.Version}]
	if match == nil {
		match = replacements[module.Version{Path: result.Module}]
	}
	if match != nil {
		if match.New.Version != "" {
			// modfile.Parse accepts quoted strings here, including URLs with
			// credentials. Never echo a malformed replacement or its error.
			if module.Check(match.New.Path, match.New.Version) != nil {
				return result, diagnostic("invalid_project", "Invalid framework replacement.", "Use a module path and matching version.", nil)
			}
			result.Kind = "module-replacement"
			result.Replacement = match.New.Path + "@" + match.New.Version
			result.Legacy = result.Legacy || match.New.Path == previousFramework
		} else {
			result.Kind = "local-replacement"
			if filepath.Clean(match.New.Path) == "framework" {
				path := filepath.Join(root, "framework")
				if info, err := os.Lstat(path); err == nil && info.IsDir() {
					dep, err := readDependency(filepath.Join(path, "go.mod"))
					if err == nil {
						declared := modfile.ModulePath(dep.data)
						result.Legacy = result.Legacy || declared == previousFramework
						if declared == result.Module {
							result.Kind = "bundled"
						}
					}
				}
			}
		}
	}
	return result, nil
}

func planFailure(err error) error {
	var reported *commandDiagnostic
	var conflict *compiler.ComponentVersionError
	switch {
	case errors.As(err, &reported):
		return reported
	case errors.As(err, &conflict):
		return diagnostic("component_version_conflict", conflict.Error(), fmt.Sprintf("Use a verified HF pin within the component bounds (min=%s before=%s).", conflict.Min, conflict.Before), nil)
	case errors.Is(err, errReplacedComponent), errors.Is(err, errFrameworkChange):
		return diagnostic("component_version_conflict", "The selected component would change the HF pin or use an unavailable or replaced version.", "Check go.mod, the exact component version and its dependencies.", nil)
	case errors.Is(err, errEditedRegistration):
		return diagnostic("modified_registration", "The registration contains local changes.", "Review the generated import and its directory before removal.", nil)
	default:
		return diagnostic("preview_failed", "Cannot determine changes safely.", "Check permissions, Go settings, dependencies and assembly in a disposable copy.", nil)
	}
}
