package aop

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Generate creates editable advice in the target package. Validate the new
// file together with the existing bindings before making any filesystem change.
func Generate(pattern, query, kind, name string, dry bool) (string, error) {
	pkgs, err := listPackages("", nil, pattern, RuntimePath)
	if err != nil {
		return "", err
	}
	var targetPkg *listedPackage
	for i, p := range pkgs {
		if p.DepOnly || p.Module == nil || !p.Module.Main || p.ImportPath == RuntimePath {
			continue
		}
		if targetPkg != nil {
			return "", fmt.Errorf("select a single package")
		}
		targetPkg = &pkgs[i]
	}
	if targetPkg == nil {
		return "", fmt.Errorf("expected a main-module package")
	}
	files, err := targetPkg.sources()
	if err != nil {
		return "", err
	}
	u := &unit{files: files, fset: token.NewFileSet()}
	d := newDependencies(u.fset, map[string]string{}, nil)
	d.add(pkgs)
	if err = u.check(targetPkg.ImportPath, d); err != nil {
		return "", err
	}
	decls, err := u.collect()
	if err != nil {
		return "", err
	}
	var selected *target
	if strings.Contains(query, "[") {
		selected, err = u.instanceTarget(strings.TrimPrefix(query, u.pkg.Path()+"."), u.advice)
		if err != nil {
			return "", err
		}
	} else {
		for _, t := range decls {
			if t.matches(query) {
				if selected != nil {
					return "", fmt.Errorf("ambiguous target %s", query)
				}
				selected = t
			}
		}
	}
	if selected == nil {
		return "", fmt.Errorf("unknown target %s", query)
	}
	if !slices.Contains(targetPkg.GoFiles, filepath.Base(selected.file.path)) {
		return "", fmt.Errorf("cannot determine build constraints for generated input %s", selected.file.path)
	}
	if name == "" {
		name = "hfAdvice_" + kind + "_"
		if recv := selected.sig.Recv(); recv != nil {
			name += receiverName(recv) + "_"
		}
		name += selected.decl.Name.Name
	}
	if !token.IsIdentifier(name) || name == "_" || name == "init" || strings.HasPrefix(name, "_") {
		return "", fmt.Errorf("invalid advice name %q", name)
	}
	path := filepath.Join(targetPkg.Dir, "aop_"+name+"_hook.go")
	if u.pkg.Scope().Lookup(name) != nil {
		return "", fmt.Errorf("symbol %s already exists", name)
	}
	data, err := newGenerator(u).skeleton(selected, name, kind)
	if err != nil {
		return "", err
	}
	u.files = append(u.files, &source{path: path, data: data})
	if err = u.check(targetPkg.ImportPath, d); err != nil {
		return "", err
	}
	if _, err = u.plan(); err != nil {
		return "", err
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

var errAmbiguousInstance = errors.New("ambiguous generic instance")

// A CLI query has no containing file. Resolve it in each active file scope.
// boundTarget interns identical instantiations, including Go type aliases.
func (u *unit) instanceTarget(query string, targets map[types.Object]*target) (*target, error) {
	expr, err := parser.ParseExprFrom(u.fset, query, query, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	// The CLI spelling Store[int].Save includes pointer receiver methods.
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		if _, indexed := unwrapInstantiation(sel.X); indexed {
			sel.X = &ast.StarExpr{Star: sel.X.Pos(), X: sel.X}
		}
	}
	resolve := func(pos token.Pos) (*target, error) {
		if err := types.CheckExpr(u.fset, u.pkg, pos, expr, &u.info); err != nil {
			return nil, err
		}
		t := u.boundTarget(expr, targets)
		if t == nil || len(t.concrete) == 0 {
			return nil, fmt.Errorf("expected a generic function or method instance: %s", query)
		}
		return t, nil
	}
	// Local names and predeclared types need only one check.
	selected, err := resolve(token.NoPos)
	if err == nil {
		return selected, nil
	}
	var origin string
	for _, file := range u.files {
		t, fileErr := resolve(file.syntax.Package)
		if fileErr != nil {
			continue
		}
		if selected != nil && selected != t {
			return nil, fmt.Errorf("%w %q in %s and %s: use distinct import aliases", errAmbiguousInstance, query, origin, file.path)
		}
		selected, origin = t, file.path
	}
	if selected == nil {
		return nil, err
	}
	return selected, nil
}

func (g *generator) skeleton(t *target, name, kind string) ([]byte, error) {
	sig := t.sig
	rt := g.importAs(RuntimePath)
	targetExpr := t.decl.Name.Name
	if len(t.concrete) == 0 && typeParams(sig).Len() > 0 {
		targetExpr = fmt.Sprintf("%s.Match(%q)", rt, t.name())
	} else if r := sig.Recv(); r != nil {
		targetExpr = "(" + g.typeName(r.Type()) + ")." + targetExpr
	} else if len(t.concrete) > 0 {
		targetExpr += "[" + typeNames(t.concrete, g.typeName) + "]"
	}
	hook := "Before"
	switch kind {
	case "before", "after", "guard":
		var params []string
		for p := range sig.Params().Variables() {
			if p.Name() == "" || p.Name() == "_" || dependsOnParams(p.Type()) {
				continue
			}
			typ := p.Type()
			// A business Point must not select the Point advice signature.
			if pointType(typ) != "" {
				typ = types.NewPointer(typ)
			}
			params = append(params, p.Name()+" "+g.typeName(typ))
		}
		if kind == "after" {
			hook = "After"
		}
		if kind == "guard" {
			if !hasError(t.declared) {
				return nil, fmt.Errorf("guard requires trailing error")
			}
			g.line("func %s(%s) error {return nil}", name, strings.Join(params, ","))
		} else {
			g.line("func %s(%s) {}", name, strings.Join(params, ","))
		}
	case "around":
		hook = "Around"
		if hasError(t.declared) {
			g.line("func %s(ctx %s.Context, p %s.Point) error { return p.Proceed() }", name, g.importAs("context"), rt)
		} else {
			g.line("func %s(ctx %s.Context, p %s.Point) { p.Proceed() }", name, g.importAs("context"), rt)
		}
	case "point":
		hook = "Around"
		g.line("func %s(ctx %s.Context, p %s.Point){", name, g.importAs("context"), rt)
		if r := sig.Recv(); r != nil && !dependsOnParams(r.Type()) {
			g.line("_,_=%s.Receiver[%s](p)", rt, g.typeName(r.Type()))
		}
		for p := range sig.Params().Variables() {
			if input(t.declared, p.Name()) >= 0 && !dependsOnParams(p.Type()) {
				g.line("_,_=%s.Arg[%s](p,%q)", rt, g.typeName(p.Type()), p.Name())
			}
		}
		g.line("_=p.Proceed()")
		for i := range businessResults(t.declared) {
			if dependsOnParams(sig.Results().At(i).Type()) {
				continue
			}
			g.line("_,_=%s.Result[%s](p,%d)", rt, g.typeName(sig.Results().At(i).Type()), i)
		}
		g.line("}")
	default:
		return nil, fmt.Errorf("expected before, after, guard, around or point")
	}
	g.line("var _=%s.Bind(%s,%s.%s(%s))", rt, targetExpr, rt, hook, name)
	header, err := buildHeader(t.file)
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	out.WriteString(header)
	fmt.Fprintf(&out, "package %s\n", g.u.pkg.Name())
	for _, imp := range g.imports {
		fmt.Fprintf(&out, "import %s %q\n", imp.alias, imp.path)
	}
	out.Write(g.body.Bytes())
	return format.Source([]byte(out.String()))
}

func buildHeader(f *source) (string, error) {
	// Ask go/build about the filename alone, so AllTags contains only
	// implicit GOOS/GOARCH tags. Explicit expressions can include OR and NOT.
	info, err := os.Stat(f.path)
	if err != nil {
		return "", err
	}
	ctx := build.Default
	ctx.UseAllFiles = true
	ctx.ReadDir = func(string) ([]os.FileInfo, error) { return []os.FileInfo{info}, nil }
	ctx.OpenFile = func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("package p\n")), nil
	}
	pkg, err := ctx.ImportDir(filepath.Dir(f.path), 0)
	if err != nil {
		return "", err
	}
	parts := pkg.AllTags
	for _, line := range buildLines(f) {
		expr, err := constraint.Parse(line)
		if err != nil {
			return "", err
		}
		parts = append(parts, "("+expr.String()+")")
	}
	if len(parts) == 0 {
		return "", nil
	}
	return "//go:build " + strings.Join(parts, " && ") + "\n\n", nil
}

func buildLines(f *source) []string {
	for _, group := range f.syntax.Comments {
		if group.Pos() > f.syntax.Package {
			break
		}
		for _, c := range group.List {
			if constraint.IsGoBuild(c.Text) {
				return []string{c.Text}
			}
		}
	}
	// Legacy constraints count only through the last blank line in the
	// leading run of blank lines and // comments. A block comment ends it.
	var lines []string
	end := 0
	for raw := range bytes.Lines(bytes.TrimPrefix(f.data, []byte("\ufeff"))) {
		line := string(bytes.TrimSpace(raw))
		if line == "" {
			end = len(lines)
		} else if !strings.HasPrefix(line, "//") {
			break
		} else if constraint.IsPlusBuild(line) {
			lines = append(lines, line)
		}
	}
	return lines[:end]
}
