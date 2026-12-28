package main

import (
	"fmt"
	"go/types"
	"slices"
	"strings"
)

// Only lines belong to the historical snapshot format. Compute contracts
// from both source trees with the same toolchain to avoid losing field order
// and method sets when the human-readable snapshot is sorted.
type surface struct {
	modulePath string
	lines      []string
	contracts  map[string]string
}

func (s *surface) snapshot() []byte {
	return []byte(strings.Join(s.lines, "\n") + "\n")
}

func (s *surface) add(pkg *types.Package) {
	path := strings.TrimPrefix(pkg.Path(), s.modulePath+"/") + "\t"
	for _, line := range signatures(pkg, s.modulePath+"/src") {
		s.lines = append(s.lines, path+line)
	}
	if s.contracts == nil {
		s.contracts = make(map[string]string)
	}
	s.contracts[path+"package name"] = pkg.Name()
	for _, name := range pkg.Scope().Names() {
		t, ok := pkg.Scope().Lookup(name).(*types.TypeName)
		if !ok || !t.Exported() {
			continue
		}
		switch def := t.Type().Underlying().(type) {
		case *types.Struct:
			// A private field can make a formerly comparable key unusable.
			if types.Comparable(def) {
				s.contracts[path+"comparable "+name] = "yes"
			}
			// Downstream packages can write nonempty positional literals
			// only if every field is exported. Empty T{} always stays valid.
			var fields []string
			for i := 0; i < def.NumFields(); i++ {
				f := def.Field(i)
				if !f.Exported() {
					break
				}
				fields = append(fields, f.Name())
			}
			if len(fields) > 0 && len(fields) == def.NumFields() {
				s.contracts[path+"positional fields "+name] = strings.Join(fields, ", ")
			}
		case *types.Interface:
			// A private embedded interface can gain a required method
			// without changing the exported interface declaration.
			def.Complete()
			var methods []string
			for i := 0; i < def.NumMethods(); i++ {
				method := def.Method(i)
				// Private method IDs contain the full import path of their owner.
				id := strings.TrimPrefix(method.Id(), s.modulePath+"/")
				methods = append(methods, id+strings.TrimPrefix(types.TypeString(method.Type(), func(p *types.Package) string {
					return strings.TrimPrefix(p.Path(), s.modulePath+"/")
				}), "func"))
			}
			slices.Sort(methods)
			s.contracts[path+"interface methods "+name] = "{" + strings.Join(methods, ", ") + "}"
		}
	}
}

func frameworkLine(path string) string {
	return fmt.Sprintf("src\tconst Framework untyped string = %q", path)
}

func compatible(before, after *surface) error {
	if after.modulePath != module || !slices.Contains(frameworkModules, before.modulePath) {
		return fmt.Errorf("unexpected framework comparison %s -> %s", before.modulePath, after.modulePath)
	}
	if before.modulePath != after.modulePath && (!slices.Contains(before.lines, frameworkLine(before.modulePath)) ||
		!slices.Contains(after.lines, frameworkLine(after.modulePath))) {
		return fmt.Errorf("module move requires matching Framework constants")
	}
	current := make(map[string]bool, len(after.lines))
	for _, line := range after.lines {
		current[line] = true
	}
	var diff []string
	for _, line := range before.lines {
		// Only the framework identity constant is expected to change when
		// comparing snapshots across the repository move.
		if before.modulePath != after.modulePath && line == frameworkLine(before.modulePath) {
			line = frameworkLine(after.modulePath)
		}
		if !current[line] {
			diff = append(diff, "removed or changed: "+line)
		}
	}
	for key, want := range before.contracts {
		got, ok := after.contracts[key]
		if !ok {
			got = "<no longer available>"
		}
		if !ok || got != want {
			diff = append(diff, fmt.Sprintf("%s: %s -> %s", key, want, got))
		}
	}
	if len(diff) == 0 {
		return nil
	}
	slices.Sort(diff)
	return fmt.Errorf("public API incompatible:\n%s", strings.Join(diff, "\n"))
}
