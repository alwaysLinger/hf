package aopcompiler

import (
	"fmt"
	"go/build"
	"go/build/constraint"
	"go/format"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Generate creates editable advice in the target package. Validate the new
// file together with the existing bindings before making any filesystem change.
func Generate(pattern, query, style, name string, dry bool) (string, error) {
	if style != "struct" && style != "func" {
		return "", fmt.Errorf("expected --style struct or func")
	}
	o, err := NewOverlay("", nil, pattern)
	if err != nil {
		return "", err
	}
	defer o.Close()
	flags, err := o.Flags(nil)
	if err != nil {
		return "", err
	}
	pkgs, err := listPackages("", flags, pattern, RuntimePath)
	if err != nil {
		return "", err
	}
	targetPkg, u, err := templatePackage(pkgs, flags)
	if err != nil {
		return "", err
	}
	selected, err := u.queryTarget(query)
	if err != nil {
		return "", err
	}
	if selected == nil {
		return "", fmt.Errorf("unknown target %s", query)
	}
	// A binding's backing file can share its base name with a local file.
	if !slices.ContainsFunc(targetPkg.GoFiles, func(name string) bool {
		return filepath.Join(targetPkg.Dir, name) == selected.file.path
	}) {
		return "", fmt.Errorf("cannot determine build constraints for generated input %s", selected.file.path)
	}
	if name == "" {
		name = "hfAspect_" + strings.ReplaceAll(selected.name(), ".", "_")
	}
	if !token.IsIdentifier(name) || name == "init" || strings.HasPrefix(name, "_") {
		return "", fmt.Errorf("invalid aspect name %q", name)
	}
	suffix, err := platformSuffix(selected.file.path)
	if err != nil {
		return "", err
	}
	scope, err := templateScope(targetPkg, u)
	if err != nil {
		return "", err
	}
	path, err := aspectPath(scope, targetPkg.Dir, name, suffix)
	if err != nil {
		return "", err
	}
	data, err := newGenerator(scope).skeleton(selected, name, style)
	if err != nil {
		return "", err
	}
	if err := u.checkTemplate(path, data); err != nil {
		return "", err
	}
	if scope != u {
		if err := scope.checkTemplate(path, data); err != nil {
			return "", fmt.Errorf("generated aspect conflicts with same-package tests: %w", err)
		}
	}
	if dry {
		return string(data), nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return path + "\n", nil
}

// Resolve the target from production declarations only.
func templatePackage(pkgs []listedPackage, flags []string) (*listedPackage, *unit, error) {
	var targetPkg *listedPackage
	for i, p := range pkgs {
		if p.DepOnly || !p.local || runtimePackage(p.ImportPath) {
			continue
		}
		if targetPkg != nil {
			return nil, nil, fmt.Errorf("select a single package")
		}
		targetPkg = &pkgs[i]
	}
	if targetPkg == nil {
		return nil, nil, fmt.Errorf("expected a main-module package")
	}
	files, err := targetPkg.sources()
	if err != nil {
		return nil, nil, err
	}
	u := &unit{files: files, fset: token.NewFileSet()}
	d := newDependencies(u.fset, map[string]string{}, nil)
	d.flags = flags
	d.add(pkgs)
	if err = u.check(targetPkg.ImportPath, d); err != nil {
		return nil, nil, err
	}
	if _, err := u.collect(); err != nil {
		return nil, nil, err
	}
	return targetPkg, u, nil
}

// Validate both the editable file and its weaving plan in this build variant.
func (u *unit) checkTemplate(path string, data []byte) error {
	file := &source{path: path, data: data}
	if err := file.parse(u.fset); err != nil {
		return err
	}
	u.files = append(u.files, file)
	if err := u.typecheck(u.pkg.Path()); err != nil {
		return err
	}
	_, err := u.plan()
	return err
}

// A production declaration also participates in white-box tests. Check
// that scope for collisions without allowing test-only targets in templates.
func templateScope(pkg *listedPackage, production *unit) (*unit, error) {
	if len(pkg.TestGoFiles) == 0 {
		return production, nil
	}
	flags := production.deps.flags
	pkgs, err := listPackages("", append(slices.Clone(flags), "-test"), pkg.ImportPath)
	if err != nil {
		return nil, err
	}
	for _, p := range pkgs {
		if p.ForTest != pkg.ImportPath || p.Name != pkg.Name {
			continue
		}
		files, err := p.sources()
		if err != nil {
			return nil, err
		}
		tests := &unit{files: files, fset: token.NewFileSet()}
		// The first generated aspect may introduce imports absent from the tests.
		deps := newDependencies(tests.fset, maps.Clone(production.deps.archives), nil)
		deps.flags = flags
		deps.add(pkgs)
		return tests, tests.check(pkg.ImportPath, deps)
	}
	return nil, fmt.Errorf("missing internal tests for %s", pkg.ImportPath)
}

// Use the same symbol and file checks for previews, writes and suggestions.
// The exclusive create in Generate also protects against concurrent writers.
func aspectPath(scope *unit, dir, name, suffix string) (string, error) {
	var conflict string
	for i := 1; ; i++ {
		candidate := name
		if i > 1 {
			candidate = fmt.Sprintf("%s%d", name, i)
		}
		path := filepath.Join(dir, "aop_"+candidate+"_aspect"+suffix+".go")
		_, err := os.Lstat(path)
		switch {
		case err == nil:
			if i == 1 {
				conflict = path
			}
		case !os.IsNotExist(err):
			return "", err
		case scope.shadowed(candidate):
			if i == 1 {
				conflict = "symbol " + name
			}
		case i == 1:
			return path, nil
		default:
			return "", fmt.Errorf("%s already exists; use --name %s", conflict, candidate)
		}
	}
}

// Let go/build identify the implicit GOOS/GOARCH suffix. Read a blank
// package so explicit build tags never get folded into the filename.
func platformSuffix(path string) (string, error) {
	base, _, _ := strings.Cut(filepath.Base(path), ".")
	if !strings.Contains(base, "_") {
		return "", nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	ctx := build.Default
	ctx.UseAllFiles = true
	ctx.ReadDir = func(string) ([]os.FileInfo, error) { return []os.FileInfo{info}, nil }
	ctx.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("package p\n")), nil }
	pkg, err := ctx.ImportDir(filepath.Dir(path), 0)
	if err != nil {
		return "", err
	}
	if len(pkg.AllTags) == 0 {
		return "", nil
	}
	parts := strings.Split(base, "_")
	return "_" + strings.Join(parts[len(parts)-len(pkg.AllTags):], "_"), nil
}

func buildHeader(file *source) string {
	var legacy []string
	for _, group := range file.syntax.Comments {
		if group.Pos() >= file.syntax.Package {
			break
		}
		for _, c := range group.List {
			if constraint.IsGoBuild(c.Text) {
				return c.Text + "\n\n"
			}
			if group != file.syntax.Doc && constraint.IsPlusBuild(c.Text) {
				legacy = append(legacy, c.Text)
			}
		}
	}
	if len(legacy) > 0 {
		return strings.Join(legacy, "\n") + "\n\n"
	}
	return ""
}

// Open declarations need Match. Concrete instances and ordinary targets
// use the same Go expressions as the inspection commands.
func (g *generator) targetExpr(t *target, rt string) string {
	if len(t.typeArgs) == 0 && len(bodyParams(t.original)) != 0 {
		return fmt.Sprintf("%s.Match(%q)", rt, t.name())
	}
	return t.expr(t.decl.Name.Name, func(pkg *types.Package) string {
		// The target comes from production, but the generator may have the
		// test variant of the same package.
		if pkg.Path() == g.u.pkg.Path() {
			return ""
		}
		return g.importAs(pkg.Path())
	})
}

func (g *generator) skeleton(t *target, name, style string) ([]byte, error) {
	// Prefer readable import names in the editable template. Keep the
	// regular generated aliases when a declaration would shadow an import.
	if strings.HasPrefix(name, g.prefix) {
		g.prefix = name + "_"
	}
	for _, path := range []string{"context", RuntimePath} {
		alias := filepath.Base(path)
		if name != alias && g.u.pkg.Scope().Lookup(alias) == nil {
			g.imports = append(g.imports, dependency{path, alias})
		}
	}
	rt, ctx := g.importAs(RuntimePath), g.importAs("context")
	aspect := name + "{}"
	signature := name
	if style == "func" {
		aspect = rt + ".Func(" + name + ")"
	} else {
		g.line("type %s struct {", name)
		if hasContext(t.original) {
			g.line("%s.RequireContext", rt)
		}
		if hasError(t.original) {
			g.line("%s.RequireError", rt)
		}
		g.line("}\n")
		signature = "(" + name + ") Process"
	}
	g.line("func %s(ctx %s.Context, p %s.Point) error {\nreturn p.Proceed()\n}\n", signature, ctx, rt)
	g.line("var _ = %s.Weave(%s, %s.WithAspect(%s))", rt, g.targetExpr(t, rt), rt, aspect)
	var out strings.Builder
	out.WriteString(buildHeader(t.file))
	fmt.Fprintf(&out, "package %s\n\nimport (\n", g.u.pkg.Name())
	for _, imp := range g.imports {
		if strings.HasPrefix(imp.alias, g.prefix) {
			out.WriteString(imp.alias + " ")
		}
		fmt.Fprintf(&out, "%q\n", imp.path)
	}
	out.WriteString(")\n\n")
	out.Write(g.body.Bytes())
	return format.Source([]byte(out.String()))
}
