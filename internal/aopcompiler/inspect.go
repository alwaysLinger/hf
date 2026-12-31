package aopcompiler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
)

type listedModule struct {
	Dir  string
	Main bool
}

type listedPackage struct {
	Dir, ImportPath, Export                     string
	GoFiles, CgoFiles, CompiledGoFiles, Imports []string
	DepOnly                                     bool
	Module                                      *listedModule
}

// Query the active build, respecting file suffixes, build constraints and
// module replacements. Dependency archives are read, never executed.
func listPackages(dir string, flags []string, patterns ...string) ([]listedPackage, error) {
	for _, pattern := range patterns {
		if pattern == "" || strings.HasPrefix(pattern, "-") || strings.HasSuffix(pattern, ".go") {
			return nil, fmt.Errorf("expected a Go package pattern, got %q", pattern)
		}
	}
	// Cross-package analysis must never launch another copy of the proxy.
	args := []string{"list", "-toolexec=", "-deps", "-compiled", "-export",
		"-json=Dir,ImportPath,Export,GoFiles,CgoFiles,CompiledGoFiles,Imports,DepOnly,Module"}
	args = append(args, flags...)
	cmd := exec.Command("go", append(args, patterns...)...)
	if dir != "" {
		cmd.Dir = dir
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list %s: %w\n%s", strings.Join(patterns, " "), err, strings.TrimSpace(stderr.String()))
	}
	var packages []listedPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p listedPackage
		if err := dec.Decode(&p); err != nil {
			return nil, err
		}
		packages = append(packages, p)
	}
	return packages, nil
}

func (p listedPackage) sources() ([]*source, error) {
	var files []*source
	for i, path := range p.CompiledGoFiles {
		if !filepath.IsAbs(path) {
			path = filepath.Join(p.Dir, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		files = append(files, &source{path: path, data: data, index: i})
	}
	return files, nil
}

type plan struct {
	*unit
	targets []target
}

func inspectPlans(dir string, flags []string, patterns ...string) ([]plan, error) {
	pkgs, err := listPackages(dir, flags, patterns...)
	if err != nil {
		return nil, err
	}
	return plansFor(dir, flags, pkgs)
}
func plansFor(dir string, flags []string, pkgs []listedPackage) ([]plan, error) {
	return selectedPlans(dir, flags, pkgs, func(p listedPackage) bool {
		// Keep explicit workspace inspections. A dependency of the selected
		// package is woven only when owned by the launching module.
		return p.Module != nil && p.Module.Main && (!p.DepOnly || OwnsDir(p.Module.Dir, dir))
	})
}

func selectedPlans(dir string, flags []string, pkgs []listedPackage, selected func(listedPackage) bool) ([]plan, error) {
	index := newDependencies(token.NewFileSet(), make(map[string]string), nil)
	index.add(pkgs)
	var plans []plan
	for _, pkg := range pkgs {
		if !selected(pkg) {
			continue
		}
		files, err := pkg.sources()
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(files, func(f *source) bool {
			return marked(f.data) || (index.listed[RuntimePath] != nil && bytes.Contains(f.data, []byte("With")))
		}) {
			continue
		}
		u := &unit{files: files, fset: token.NewFileSet()}
		deps := newDependencies(u.fset, index.archives, nil)
		deps.listed = index.listed
		deps.dir = dir
		deps.flags = flags
		if err := u.check(pkg.ImportPath, deps); err != nil {
			return nil, err
		}
		targets, err := u.plan()
		if err != nil {
			return nil, err
		}
		if !pkg.DepOnly && len(targets) > 0 {
			plans = append(plans, plan{u, targets})
		}
	}
	return plans, nil
}

// Check statically validates all compile-time AOP bindings in the selected
// packages under dir without writing any files or compiling executables.
func Check(dir string, flags []string, patterns ...string) error {
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	_, err := inspectPlans(dir, flags, patterns...)
	return err
}

// Binding describes one resolved advice at its binding site. Required refers
// only to this declaration, even when another binding in the package uses Require.
type Binding struct {
	Package, Target, Advice, Kind, Source, File string
	Line, Priority                              int
	Required                                    bool
}

// Use physical locations for ordinary Go files, ignoring user //line markers.
// cmd/cgo puts generated input in GOCACHE. Only follow its position mapping
// back to an active CgoFile in this package.
func (p plan) bindingPosition(at token.Pos) (token.Position, error) {
	pkg := p.deps.listed[p.pkg.Path()]
	raw := p.fset.PositionFor(at, false)
	if filepath.Dir(raw.Filename) == pkg.Dir && slices.Contains(pkg.GoFiles, filepath.Base(raw.Filename)) {
		return raw, nil
	}
	adj := p.fset.PositionFor(at, true)
	if filepath.Dir(adj.Filename) == pkg.Dir && slices.Contains(pkg.CgoFiles, filepath.Base(adj.Filename)) {
		for _, f := range p.files {
			if f.path == raw.Filename && ast.IsGenerated(f.syntax) && p.fset.Position(f.syntax.Package).Filename == adj.Filename {
				return adj, nil
			}
		}
	}
	return token.Position{}, fmt.Errorf("cannot map AOP binding in %s to an active source file", pkg.ImportPath)
}

// Bindings reports the validated advice chain of each target in entry order.
// Plain metadata tags have no advice. This does not inspect a compiled binary.
func Bindings(dir string, flags []string, patterns ...string) ([]Binding, error) {
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	plans, err := inspectPlans(dir, flags, patterns...)
	if err != nil {
		return nil, err
	}
	return bindings(plans)
}

// ComponentBindings resolves the named components as targets for diagnostics.
// Dependencies still supply types and advice without becoming targets themselves.
func ComponentBindings(dir string, names []string) ([]Binding, error) {
	if len(names) == 0 {
		return nil, nil
	}
	pkgs, err := listPackages(dir, nil, names...)
	if err != nil {
		return nil, err
	}
	plans, err := selectedPlans(dir, nil, pkgs, func(p listedPackage) bool { return !p.DepOnly })
	if err != nil {
		return nil, err
	}
	return bindings(plans)
}

func bindings(plans []plan) ([]Binding, error) {
	var rows []Binding
	for _, p := range plans {
		for _, t := range p.targets {
			for _, h := range t.hooks {
				pos, err := p.bindingPosition(h.pos)
				if err != nil {
					return nil, err
				}
				b := Binding{
					Package: p.pkg.Path(), Target: t.name(), Advice: h.name, Kind: h.kind,
					File: pos.Filename, Line: pos.Line, Priority: h.priority,
				}
				switch {
				case h.ann != nil:
					b.Source, b.Required = "annotation", h.ann.required
				case h.spec != nil:
					b.Source, b.Required = "bind", p.required[h.spec] != nil
				default:
					b.Source = "directive"
				}
				rows = append(rows, b)
			}
		}
	}
	return rows, nil
}

func (t target) name() string {
	name := t.decl.Name.Name
	if recv := t.sig.Recv(); recv != nil {
		name = receiverName(recv) + "." + name
	}
	return name
}

func (t target) matches(query string) bool {
	if query == t.name() {
		return true
	}
	// Retain queries using an alias from a pre-existing method declaration.
	if recv := t.sig.Recv(); recv != nil {
		spelling := types.TypeString(recv.Type(), func(*types.Package) string { return "" })
		return query == strings.TrimPrefix(spelling, "*")+"."+t.decl.Name.Name
	}
	return false
}

func location(p token.Position) string {
	name := p.Filename
	if cwd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(cwd, name); err == nil {
			name = rel
		}
	}
	return fmt.Sprintf("%s:%d", filepath.ToSlash(name), p.Line)
}

func (u *unit) at(pos token.Pos) string { return location(u.fset.Position(pos)) }

func (h hook) identity() string {
	return h.fn.Pkg().Path() + "." + h.fn.Name()
}

func (u *unit) definition(h hook) string {
	return u.at(h.fn.Pos())
}

func (u *unit) explain(t target) string {
	var out strings.Builder
	fmt.Fprintf(&out, "%s.%s  %s\n\n", u.pkg.Path(), t.name(), u.at(t.decl.Pos()))
	for _, a := range t.annotations {
		fmt.Fprintln(&out, a.detail())
	}
	table := tabwriter.NewWriter(&out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "PRIORITY\tKIND\tADVICE\tDEFINED\tBOUND\tBINDINGS")
	for _, h := range t.hooks {
		fmt.Fprintf(table, "%d\t%s\t%s\t%s\t%s\t%s\n", h.priority, h.kind, h.name, u.definition(h), u.at(h.pos), u.bindings(t, h))
	}
	table.Flush()
	return out.String()
}

func (u *unit) bindings(t target, h hook) string {
	typ := func(x types.Type) string { return types.TypeString(x, types.RelativeTo(u.pkg)) }
	details := h.ruleDetails()
	for _, b := range h.bindings {
		if b.option != "" || b.next || (b.index == 0 && hasContext(t.sig)) {
			continue
		}
		v := t.sig.Params().At(b.index)
		name := v.Name()
		if b.address {
			name = "&" + name
		}
		details = append(details, name+" "+typ(v.Type()))
	}
	for _, s := range h.slots {
		if s.name != "" {
			details = append(details, s.name+" "+typ(t.sig.Params().At(s.index).Type()))
		} else {
			details = append(details, fmt.Sprintf("[%d] %s", s.index, typ(t.sig.Results().At(s.index).Type())))
		}
	}
	for _, recv := range h.receivers {
		details = append(details, "receiver "+typ(recv))
	}
	return strings.Join(details, ", ")
}

func (h hook) ruleDetails() []string {
	var fields []string
	if h.ann != nil {
		fields = append(fields, h.ann.detail())
	}
	if len(h.excluded) > 0 {
		fields = append(fields, "exclude="+strings.Join(h.excluded, "|"))
	}
	if len(h.patterns) > 0 {
		fields = append(fields, "match="+strings.Join(h.patterns, "|"))
	}
	for _, b := range h.bindings {
		if b.option == "" {
			continue
		}
		fields = append(fields, b.option+"="+formatOptionBinding(b))
	}
	return fields
}

func formatOptionBinding(b binding) string {
	if b.ann != nil {
		return b.ann.typ.String()
	}
	providerName := "<closure>"
	if b.optFn != nil {
		providerName = b.optFn.Name()
	}
	switch b.form {
	case optFormLiteral:
		return b.literal
	case optFormLazyValue:
		return "lazy(" + b.literal + ")"
	case optFormCall:
		if b.withMeta {
			return "call-meta(" + providerName + ")"
		}
		return "call(" + providerName + ")"
	case optFormLazyCall:
		if b.withMeta {
			return "lazy-meta(" + providerName + ")"
		}
		return "lazy(" + providerName + ")"
	case optFormFunc:
		if b.withMeta {
			return "metafunc(" + providerName + ")"
		}
		return "func(" + providerName + ")"
	case optFormMetaClosure:
		return "metafunc(" + providerName + ")"
	default:
		return b.literal
	}
}

func (h hook) matches(query string) bool {
	if query == h.identity() || query == h.name {
		return true
	}
	return query == h.fn.Name() || query == h.fn.Pkg().Name()+"."+h.fn.Name()
}

// Inspect reports only validated plans in the current working directory.
func Inspect(command, pattern, query string) (string, error) {
	return InspectDir("", command, pattern, query)
}

// InspectDir reports only validated plans under dir. A short symbol must be
// unambiguous within the selected packages.
func InspectDir(dir, command, pattern, query string) (string, error) {
	switch command {
	case "explain", "preview", "usages":
	default:
		return "", fmt.Errorf("unsupported inspect command %q", command)
	}
	plans, err := inspectPlans(dir, nil, pattern)
	if err != nil {
		return "", err
	}
	var matches []string
	var selected plan
	var index int
	uses := map[string][]string{}
	for _, p := range plans {
		// Keep usages of standalone metadata visible, but match the compiler's
		// target set and helper numbering when showing actual wrapper code.
		if command != "usages" {
			p.targets = slices.DeleteFunc(p.targets, func(t target) bool { return len(t.hooks) == 0 })
		}
		for i, t := range p.targets {
			full := p.pkg.Path() + "." + t.name()
			if command != "usages" {
				if t.matches(strings.TrimPrefix(query, p.pkg.Path()+".")) {
					matches = append(matches, full)
					selected, index = p, i
				}
				continue
			}
			for _, a := range t.annotations {
				n := types.Unalias(a.typ).(*types.Named).Obj()
				key := n.Pkg().Path() + "." + n.Name()
				if query == key || query == n.Name() || query == n.Pkg().Name()+"."+n.Name() {
					if !slices.Contains(matches, key) {
						matches = append(matches, key)
					}
					uses[key] = append(uses[key], fmt.Sprintf("  %s  %s  bound %s", full, a.detail(), p.at(a.pos)))
				}
			}
			for _, h := range t.hooks {
				key := h.identity()
				if h.matches(query) && !slices.Contains(matches, key) {
					matches = append(matches, key)
				}
				row := fmt.Sprintf("  %s  %s  priority=%d  %s  bound %s", full, h.kind, h.priority, p.at(t.decl.Pos()), p.at(h.pos))
				if fields := h.ruleDetails(); len(fields) > 0 {
					row += "  " + strings.Join(fields, ", ")
				}
				uses[key] = append(uses[key], row)
			}
		}
	}
	if len(matches) > 1 {
		slices.Sort(matches)
		return "", fmt.Errorf("ambiguous %q, qualify the name or narrow the package pattern:\n  %s", query, strings.Join(matches, "\n  "))
	}
	if command == "usages" {
		if len(matches) == 0 {
			return "", fmt.Errorf("no usages of %q in %s", query, pattern)
		}
		rows := uses[matches[0]]
		slices.Sort(rows)
		return matches[0] + "\n" + strings.Join(rows, "\n") + "\n", nil
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("no woven target %q in %s", query, pattern)
	}
	if command == "preview" {
		return selected.preview(index)
	}
	return selected.explain(selected.targets[index]), nil
}

// Render the selected entry from the complete generated file so helpers
// keep exactly the same names and import aliases as the real build.
func (p plan) preview(index int) (string, error) {
	data, usedProviders, err := p.entries(p.targets)
	if err != nil {
		return "", err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "hf_entries.go", data, parser.SkipObjectResolution)
	if err != nil {
		return "", err
	}
	selected := p.targets[index]
	body := selected.decl
	var entry *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			if index == 0 {
				entry = fn
				break
			}
			index--
		}
	}
	if entry == nil {
		return "", fmt.Errorf("generated entry missing")
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "package %s\n\n", p.pkg.Name())
	for _, imp := range file.Imports {
		if imp.Name != nil {
			fmt.Fprintf(&out, "import %s %s\n", imp.Name, imp.Path.Value)
		} else {
			fmt.Fprintf(&out, "import %s\n", imp.Path.Value)
		}
	}
	out.WriteString("\n")
	if meta := metadataDecl(file, body.Name.Name+"Meta"); meta != nil {
		if err := format.Node(&out, fset, meta); err != nil {
			return "", err
		}
		out.WriteString("\n\n")
	}
	out.Write(data[fset.Position(entry.Pos()).Offset:fset.Position(entry.End()).Offset])
	out.WriteString("\n\n// Extracted body\n")
	if err := format.Node(&out, p.fset, body); err != nil {
		return "", err
	}
	out.WriteByte('\n')
	for _, prov := range usedProviders {
		if !targetUsesProvider(selected, prov) {
			continue
		}
		label := "Provider"
		for _, a := range selected.annotations {
			if a.value == prov {
				label = "Annotation"
			}
		}
		out.WriteString("\n// " + label + "\nvar " + prov.name + " = ")
		if err := format.Node(&out, p.fset, prov.expr); err != nil {
			return "", err
		}
		out.WriteByte('\n')
	}
	return out.String(), nil
}

func targetUsesProvider(t target, prov *provider) bool {
	for _, a := range t.annotations {
		if a.value == prov {
			return true
		}
	}
	for _, h := range t.hooks {
		for _, b := range h.bindings {
			if b.prov == prov {
				return true
			}
		}
	}
	return false
}

func metadataDecl(file *ast.File, name string) *ast.GenDecl {
	for _, d := range file.Decls {
		if gen, ok := d.(*ast.GenDecl); ok && gen.Tok == token.VAR {
			if gen.Specs[0].(*ast.ValueSpec).Names[0].Name == name {
				return gen
			}
		}
	}
	return nil
}
