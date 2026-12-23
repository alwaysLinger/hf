package main

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type provider struct {
	fn         *ast.FuncDecl
	result, as string
	needs      []string
	priority   int
}

type hook struct {
	name     string
	priority int
}

type source struct {
	fset      *token.FileSet
	files     []*ast.File
	functions map[string]*ast.FuncDecl
	methods   map[string]map[string]*ast.FuncDecl
	hooks     map[*ast.FuncDecl][]hook
	providers []*provider
	service   *ast.InterfaceType
}

func (s *source) at(node ast.Node, format string, args ...any) error {
	return fmt.Errorf("%s: %s", s.fset.Position(node.Pos()), fmt.Sprintf(format, args...))
}

func readSource(opt options) (*source, error) {
	if !token.IsIdentifier(opt.factory) || !token.IsIdentifier(opt.target) || !token.IsIdentifier(base(opt.input)) {
		return nil, fmt.Errorf("invalid local input, target or factory name")
	}
	excluded := map[string]bool{output: true}
	for _, f := range strings.Split(opt.exclude, ",") {
		if f == "" {
			continue
		}
		if filepath.Base(f) != f || !strings.HasSuffix(f, ".go") {
			return nil, fmt.Errorf("expected .go basename in -exclude: %q", f)
		}
		excluded[f] = true
	}
	entries, err := os.ReadDir(opt.dir)
	if err != nil {
		return nil, err
	}
	s := &source{fset: token.NewFileSet(), functions: map[string]*ast.FuncDecl{}, methods: map[string]map[string]*ast.FuncDecl{}, hooks: map[*ast.FuncDecl][]hook{}}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || excluded[name] || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		ok, err := build.Default.MatchFile(opt.dir, name)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		data, err := os.ReadFile(filepath.Join(opt.dir, name))
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(s.fset, name, data, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		if len(s.files) > 0 && f.Name.Name != s.files[0].Name.Name {
			return nil, s.at(f, "mixed package names")
		}
		s.files = append(s.files, f)
		consumed := map[*ast.Comment]bool{}
		for _, node := range f.Decls {
			switch d := node.(type) {
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					t, ok := spec.(*ast.TypeSpec)
					if !ok || t.Name.Name != opt.target {
						continue
					}
					if t.TypeParams != nil {
						return nil, s.at(t, "generic target not supported")
					}
					s.service, _ = t.Type.(*ast.InterfaceType)
				}
			case *ast.FuncDecl:
				if d.Recv == nil {
					s.functions[d.Name.Name] = d
				} else if recv := base(typeName(d.Recv.List[0].Type)); recv != "" {
					if s.methods[recv] == nil {
						s.methods[recv] = map[string]*ast.FuncDecl{}
					}
					s.methods[recv][d.Name.Name] = d
				}
				if d.Doc == nil {
					continue
				}
				for _, c := range d.Doc.List {
					line := directive(c)
					if line == "" {
						continue
					}
					if err := s.annotate(d, c, strings.Fields(line)); err != nil {
						return nil, err
					}
					consumed[c] = true
				}
			}
		}
		for _, cg := range f.Comments {
			for _, c := range cg.List {
				if directive(c) != "" && !consumed[c] {
					return nil, s.at(c, "orphan hf directive; attach it directly to a function or method")
				}
			}
		}
	}
	if s.service == nil || len(s.service.Methods.List) == 0 {
		return nil, fmt.Errorf("missing nonempty local interface %s", opt.target)
	}
	if fn := s.functions[opt.factory]; fn != nil {
		return nil, s.at(fn, "factory %s already declared", opt.factory)
	}
	return s, nil
}

func directive(c *ast.Comment) string {
	line := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
	if strings.HasPrefix(line, "hf:") {
		return line
	}
	return ""
}

func base(t string) string { return strings.TrimPrefix(t, "*") }

// Keep the signature subset explicit. Unknown selectors are never guessed.
func typeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		if id, ok := t.X.(*ast.Ident); ok {
			return "*" + id.Name
		}
	case *ast.SelectorExpr:
		if pkg, ok := t.X.(*ast.Ident); ok && pkg.Name == "context" && t.Sel.Name == "Context" {
			return "context.Context"
		}
	}
	return ""
}

func fields(fl *ast.FieldList) []string {
	var out []string
	if fl != nil {
		for _, f := range fl.List {
			for i := 0; i < max(1, len(f.Names)); i++ {
				out = append(out, typeName(f.Type))
			}
		}
	}
	return out
}

func (s *source) annotate(fn *ast.FuncDecl, c *ast.Comment, tokens []string) error {
	var priority int
	var as, hookName string
	kind, args := tokens[0], tokens[1:]
	switch kind {
	case "hf:provider":
		if fn.Recv != nil || fn.Type.TypeParams != nil {
			return s.at(c, "expected a non-generic constructor function")
		}
		for _, p := range s.providers {
			if p.fn == fn {
				return s.at(c, "duplicate provider directive")
			}
		}
	case "hf:around":
		if fn.Recv == nil || typeName(fn.Recv.List[0].Type) == "" || len(args) == 0 || !token.IsIdentifier(args[0]) {
			return s.at(c, "expected //hf:around Hook on a method with a local receiver")
		}
		hookName, args = args[0], args[1:]
	default:
		return s.at(c, "unknown directive %s", kind)
	}
	used := map[string]bool{}
	for _, v := range args {
		key, value, ok := strings.Cut(v, "=")
		if !ok || used[key] {
			return s.at(c, "invalid or duplicate directive option %q", v)
		}
		used[key] = true
		switch {
		case key == "as" && kind == "hf:provider" && token.IsIdentifier(value):
			as = value
		case key == "priority":
			n, err := strconv.Atoi(value)
			if err != nil {
				return s.at(c, "invalid priority %s", value)
			}
			priority = n
		default:
			return s.at(c, "unknown directive option %q", v)
		}
	}
	if kind == "hf:around" {
		for _, prev := range s.hooks[fn] {
			if prev.name == hookName {
				return s.at(c, "duplicate hook %s", hookName)
			}
		}
		s.hooks[fn] = append(s.hooks[fn], hook{hookName, priority})
		return nil
	}
	deps, results := fields(fn.Type.Params), fields(fn.Type.Results)
	if len(results) != 1 || results[0] == "" || results[0] == "context.Context" || slices.Contains(deps, "") || slices.Contains(deps, "context.Context") {
		return s.at(fn, "provider %s requires local named dependencies and one local result", fn.Name)
	}
	s.providers = append(s.providers, &provider{fn, results[0], as, deps, priority})
	return nil
}
