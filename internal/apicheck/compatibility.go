package main

import (
	"fmt"
	"go/types"
	"path"
	"slices"
	"strings"
)

// Only lines belong to the historical snapshot format. Compute contracts
// from both source trees with the same toolchain to avoid losing field order
// and method sets when the human-readable snapshot is sorted.
type surface struct {
	modulePath string
	legacy     bool
	lines      []string
	contracts  map[string]string
	packages   map[string]*types.Package
}

func (s *surface) prefix() string {
	if s.legacy {
		return s.modulePath + "/src"
	}
	return s.modulePath
}

func (s *surface) relative(pkg *types.Package) string {
	if pkg.Path() == s.prefix() {
		return "."
	}
	return strings.TrimPrefix(pkg.Path(), s.prefix()+"/")
}

func (s *surface) snapshot() []byte {
	// Compare declarations relative to each framework's root, but preserve
	// the original directory spelling when reproducing signed-off snapshots.
	var out strings.Builder
	for _, line := range s.lines {
		if s.legacy {
			if fields, root := strings.CutPrefix(line, ".\t"); root {
				line = "src\t" + fields
			} else {
				line = "src/" + line
			}
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}
	return []byte(out.String())
}

func (s *surface) add(pkg *types.Package) {
	if s.packages == nil {
		s.packages = make(map[string]*types.Package)
	}
	s.packages[pkg.Path()] = pkg
	path := s.relative(pkg) + "\t"
	for _, line := range signatures(pkg, s.prefix(), nil) {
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
				id := method.Id()
				if !method.Exported() && method.Pkg() != nil {
					id = s.relative(method.Pkg()) + "." + method.Name()
				}
				methods = append(methods, id+strings.TrimPrefix(types.TypeString(method.Type(), s.relative), "func"))
			}
			slices.Sort(methods)
			s.contracts[path+"interface methods "+name] = "{" + strings.Join(methods, ", ") + "}"
		}
	}
}

func frameworkLine(path string) string {
	return fmt.Sprintf(".\tconst Framework untyped string = %q", path)
}

// A package can move named types into a new subpackage while keeping
// aliases. Compare the old spelling too, using the real declarations and
// methods. Never collapse two pre-existing package identities or a different
// type with the same name. The snapshot always shows the actual aliases.
func (s *surface) reexports(before *surface) map[*types.Package]*types.Package {
	homes := make(map[*types.Package]*types.Package)
children:
	for key, child := range s.packages {
		parent := s.packages[path.Dir(key)]
		if parent == nil || before.contracts[s.relative(child)+"\tpackage name"] != "" || before.contracts[s.relative(parent)+"\tpackage name"] == "" {
			continue
		}
		found := false
		for _, name := range child.Scope().Names() {
			target, ok := child.Scope().Lookup(name).(*types.TypeName)
			if !ok || !target.Exported() {
				continue
			}
			old := parent.Scope().Lookup(name)
			if old == nil {
				continue
			}
			alias, ok := old.(*types.TypeName)
			if !ok || !alias.IsAlias() || target.IsAlias() || !types.Identical(alias.Type(), target.Type()) {
				continue children
			}
			found = true
		}
		if found {
			homes[child] = parent
		}
	}
	return homes
}

func compatible(before, after *surface) error {
	return frameworkHistory().compatible(before, after)
}

func (h moduleHistory) compatible(before, after *surface) error {
	if after.modulePath != module || !h.known(before.modulePath) {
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
	if homes := after.reexports(before); len(homes) > 0 {
		for _, pkg := range after.packages {
			for _, line := range signatures(pkg, after.prefix(), homes) {
				current[after.relative(pkg)+"\t"+line] = true
			}
		}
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
		if before.legacy && !after.legacy && key == ".\tpackage name" && want == "bundle" {
			want = "hf"
		}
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
