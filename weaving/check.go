package weaving

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/importer"
	"go/parser"
	"go/types"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const aspectPath = "github.com/hyperf/hf/aspect"

func goList(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", append([]string{"list"}, args...)...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list in %s: %w: %s", dir, err, stderr.String())
	}
	return out, nil
}

// Ask the selected Go toolchain for dependency export data only. Building
// the target package at this point would require wrappers to exist already.
func (u *unit) dependencies(dir string) (types.Importer, error) {
	paths := map[string]bool{aspectPath: true, "context": true}
	for _, f := range u.files {
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return nil, err
			}
			paths[path] = true
		}
	}
	args := []string{"-export", "-deps", "-f", "{{if .Export}}{{.ImportPath}}|{{.Export}}{{end}}", "--"}
	out, err := goList(dir, append(args, slices.Sorted(maps.Keys(paths))...)...)
	if err != nil {
		return nil, err
	}
	data := map[string]string{}
	for line := range strings.Lines(string(out)) {
		path, file, ok := strings.Cut(strings.TrimSpace(line), "|")
		if ok {
			data[path] = file
		}
	}
	return importer.ForCompiler(u.fset, "gc", func(path string) (io.ReadCloser, error) {
		file, ok := data[path]
		if !ok {
			return nil, fmt.Errorf("no Go export data for %s", path)
		}
		return os.Open(file)
	}), nil
}

func (u *unit) generate(dir string, report *Inspection) ([]byte, error) {
	deps, err := u.dependencies(dir)
	if err != nil {
		return nil, err
	}
	ctx, err := deps.Import("context")
	if err != nil {
		return nil, err
	}
	// Pass one reads signatures. References to wrappers, including package
	// initializers, may still be unresolved. Pass two checks every error.
	config := types.Config{Importer: deps, IgnoreFuncBodies: true, Error: func(error) {}}
	info := types.Info{Defs: map[*ast.Ident]types.Object{}}
	pkg, _ := config.Check("_/"+u.name, u.fset, u.files, &info)
	targets, err := u.resolveRules(&info)
	if err != nil {
		return nil, err
	}
	w := newWriter(pkg)
	for _, t := range targets {
		fn, ok := info.Defs[t.method.Name].(*types.Func)
		if !ok {
			return nil, fmt.Errorf("invalid or duplicate method %s", t.method.Name)
		}
		if err := w.wrapper(t, fn.Signature(), ctx.Scope().Lookup("Context").Type()); err != nil {
			return nil, fmt.Errorf("%s: %w", u.fset.Position(t.method.Name.Pos()), err)
		}
		if report != nil {
			name := localReceiver(fn.Signature()).Obj().Name()
			report.add(t, name, u.fset.PositionFor(t.method.Pos(), false))
		}
	}
	src, err := w.render()
	if err != nil {
		return nil, err
	}
	generated, err := parser.ParseFile(u.fset, filepath.Join(dir, filename), src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	config = types.Config{Importer: deps}
	info = types.Info{Defs: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
	if _, err = config.Check("_/"+u.name, u.fset, append(u.files, generated), &info); err != nil {
		return nil, fmt.Errorf("checking woven package: %w", err)
	}
	if err := u.checkBypass(&info); err != nil {
		return nil, err
	}
	return src, nil
}

// Compare actual method objects, including method values and promoted methods.
// AST order keeps the first diagnostic stable across runs.
func (u *unit) checkBypass(info *types.Info) error {
	for _, f := range u.files {
		for n := range ast.Preorder(f) {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			selection := info.Selections[sel]
			if selection == nil || selection.Kind() == types.FieldVal {
				continue
			}
			for _, t := range u.targets {
				if sel.Sel.Name != t.method.Name.Name {
					continue
				}
				body := info.Defs[t.method.Name].(*types.Func)
				if selection.Obj() != body {
					iface, ok := selection.Recv().Underlying().(*types.Interface)
					recv := body.Signature().Recv().Type()
					if !ok || !(types.Implements(recv, iface) || types.Implements(types.NewPointer(recv), iface)) {
						continue
					}
				}
				return fmt.Errorf("%s: %s bypasses advice, use %s", u.fset.Position(sel.Sel.Pos()), sel.Sel.Name, t.public)
			}
		}
	}
	return nil
}

// TypeString prints local names directly and imports external packages under
// consistent, collision-free aliases, even across differently aliased files.
type writer struct {
	pkg                                        *types.Package
	used                                       map[string]bool
	imports                                    map[string]string
	body                                       bytes.Buffer
	recv, ctx, input, bound, err, zero, aspect string
}

func newWriter(pkg *types.Package) *writer {
	w := &writer{pkg: pkg, used: map[string]bool{}, imports: map[string]string{}}
	for _, name := range pkg.Scope().Names() {
		w.used[name] = true
	}
	w.recv, w.ctx, w.input = w.fresh("target"), w.fresh("ctx"), w.fresh("input")
	w.bound, w.err, w.zero = w.fresh("bound"), w.fresh("err"), w.fresh("zero")
	w.aspect = w.fresh("aspect")
	w.imports[aspectPath] = w.aspect
	return w
}

func (w *writer) fresh(name string) string {
	for w.used[name] || types.Universe.Lookup(name) != nil {
		name += "_"
	}
	w.used[name] = true
	return name
}

func (w *writer) typeName(t types.Type) string {
	return types.TypeString(t, func(p *types.Package) string {
		if p == w.pkg {
			return ""
		}
		if _, exists := w.imports[p.Path()]; !exists {
			w.imports[p.Path()] = w.fresh(p.Name())
		}
		return w.imports[p.Path()]
	})
}

func localReceiver(sig *types.Signature) *types.Named {
	base := types.Unalias(sig.Recv().Type())
	if ptr, ok := base.(*types.Pointer); ok {
		base = types.Unalias(ptr.Elem())
	}
	named, _ := base.(*types.Named)
	return named
}

func (w *writer) wrapper(t target, sig *types.Signature, contextType types.Type) error {
	in, out := sig.Params(), sig.Results()
	if sig.Recv() == nil || sig.RecvTypeParams().Len() != 0 || sig.Variadic() || in.Len() != 2 || out.Len() != 2 ||
		!types.Identical(in.At(0).Type(), contextType) || !types.Identical(out.At(1).Type(), types.Universe.Lookup("error").Type()) {
		return fmt.Errorf("%s requires a non-generic receiver and (context.Context, In) (Out, error)", t.method.Name)
	}
	// A missing receiver is represented by an invalid type during pass one.
	// Diagnose the declaration here instead of formatting "invalid type".
	if named := localReceiver(sig); named == nil || named.Obj().Pkg() != w.pkg {
		return fmt.Errorf("missing or invalid local receiver for %s", t.method.Name)
	}
	fmt.Fprintf(&w.body, "\nfunc (%s %s) %s(%s %s, %s %s) (%s, error) {\n",
		w.recv, w.typeName(sig.Recv().Type()), t.public, w.ctx, w.typeName(contextType), w.input, w.typeName(in.At(1).Type()), w.typeName(out.At(0).Type()))
	if t.once {
		fmt.Fprintf(&w.body, "return %s.InvokeOnce(%s, %q, %s, %s.%s", w.aspect, w.ctx, t.public, w.input, w.recv, t.method.Name)
	} else {
		fmt.Fprintf(&w.body, "%s, %s := %s.Bind(%q, %s.%s", w.bound, w.err, w.aspect, t.public, w.recv, t.method.Name)
	}
	for _, a := range t.chain {
		if id, self := strings.CutPrefix(a.name, "self."); self {
			// The receiver variable is addressable. A method value or an
			// Around field is checked against the generated call in pass two.
			obj, _, _ := types.LookupFieldOrMethod(sig.Recv().Type(), true, w.pkg, id)
			if obj == nil {
				return fmt.Errorf("missing or ambiguous receiver advice %q", a.name)
			}
			fmt.Fprintf(&w.body, ", %s.%s", w.recv, id)
			continue
		}
		obj := w.pkg.Scope().Lookup(a.name)
		switch obj.(type) {
		case *types.Func, *types.Var:
		default:
			return fmt.Errorf("missing package advice %q", a.name)
		}
		fmt.Fprintf(&w.body, ", %s", a.name)
	}
	if t.once {
		fmt.Fprintln(&w.body, ")\n}")
		return nil
	}
	fmt.Fprintf(&w.body, ")\nif %s != nil { var %s %s; return %s, %s }\n", w.err, w.zero, w.typeName(out.At(0).Type()), w.zero, w.err)
	fmt.Fprintf(&w.body, "return %s(%s,%s)\n}\n", w.bound, w.ctx, w.input)
	return nil
}

func (w *writer) render() ([]byte, error) {
	var src bytes.Buffer
	fmt.Fprintf(&src, "%s\npackage %s\n\nimport (\n", header, w.pkg.Name())
	for _, path := range slices.Sorted(maps.Keys(w.imports)) {
		fmt.Fprintf(&src, "%s %q\n", w.imports[path], path)
	}
	src.WriteString(")\n")
	src.Write(w.body.Bytes())
	return format.Source(src.Bytes())
}
