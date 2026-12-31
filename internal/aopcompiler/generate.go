package aopcompiler

import (
	"fmt"
	"go/format"
	"go/token"
	"os"
	"path/filepath"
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
	for _, t := range decls {
		if t.matches(query) {
			if selected != nil {
				return "", fmt.Errorf("ambiguous target %s", query)
			}
			selected = t
		}
	}
	if selected == nil {
		return "", fmt.Errorf("unknown target %s", query)
	}
	if name == "" {
		name = "hfAdvice_" + kind + "_" + strings.ReplaceAll(selected.name(), ".", "_")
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

func (g *generator) skeleton(t *target, name, kind string) ([]byte, error) {
	sig := t.sig
	if sig.Variadic() || sig.TypeParams().Len() > 0 || sig.RecvTypeParams().Len() > 0 {
		return nil, fmt.Errorf("generic or variadic targets are unsupported")
	}
	rt := g.importAs(RuntimePath)
	targetExpr := t.decl.Name.Name
	if r := sig.Recv(); r != nil {
		targetExpr = "(" + g.typeName(r.Type()) + ")." + targetExpr
	}
	hook := "Before"
	var params []string
	if kind != "point" {
		for p := range sig.Params().Variables() {
			if p.Name() == "" || p.Name() == "_" {
				continue
			}
			if kind == "around" && p.Name() == "next" {
				return nil, fmt.Errorf("target parameter next conflicts with continuation")
			}
			params = append(params, p.Name()+" "+g.typeName(p.Type()))
		}
	}
	switch kind {
	case "before":
		g.line("func %s(%s) {}", name, strings.Join(params, ","))
	case "guard":
		if !hasError(sig) {
			return nil, fmt.Errorf("guard requires trailing error")
		}
		g.line("func %s(%s) error {return nil}", name, strings.Join(params, ","))
	case "around":
		hook = "Around"
		var results []string
		for r := range sig.Results().Variables() {
			results = append(results, g.typeName(r.Type()))
		}
		returns, call := "", "next()"
		if len(results) > 0 {
			returns = "(" + strings.Join(results, ",") + ")"
			call = "return next()"
		}
		params = append(params, "next func()"+returns)
		g.line("func %s(%s)%s{%s}", name, strings.Join(params, ","), returns, call)
	case "point":
		hook = "Around"
		g.line("func %s(p %s.Point){", name, rt)
		if r := sig.Recv(); r != nil {
			g.line("_,_=%s.Receiver[%s](p)", rt, g.typeName(r.Type()))
		}
		for p := range sig.Params().Variables() {
			if input(sig, p.Name()) >= 0 {
				g.line("_,_=%s.Arg[%s](p,%q)", rt, g.typeName(p.Type()), p.Name())
			}
		}
		g.line("_=p.Proceed()")
		for i := range businessResults(sig) {
			g.line("_,_=%s.Result[%s](p,%d)", rt, g.typeName(sig.Results().At(i).Type()), i)
		}
		g.line("}")
	default:
		return nil, fmt.Errorf("expected before, guard, around or point")
	}
	g.line("var _=%s.Bind(%s,%s.%s(%s))", rt, targetExpr, rt, hook, name)
	var out strings.Builder
	fmt.Fprintf(&out, "package %s\n", g.u.pkg.Name())
	for _, imp := range g.imports {
		fmt.Fprintf(&out, "import %s %q\n", imp.alias, imp.path)
	}
	out.Write(g.body.Bytes())
	return format.Source([]byte(out.String()))
}
