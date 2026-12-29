// Package aop translates annotated Go declarations into typed wrappers.
package aop

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// RuntimePath is the canonical import path of the public AOP runtime package.
const RuntimePath = "github.com/hyperf/hf/src/aop"

type source struct {
	path   string
	index  int
	data   []byte
	syntax *ast.File
}

type unit struct {
	external string // Only this binding file can opt a dependency into weaving.
	required map[*ast.ValueSpec]*ast.CallExpr
	fset     *token.FileSet
	pkg      *types.Package
	info     types.Info
	sizes    types.Sizes
	files    []*source
	deps     *dependencies
	exports  []*provider
	specs    map[*types.Var][]hook
	advice   map[types.Object]*target
}

// Compile replaces only the Go inputs for this single compiler invocation.
// The compiler consumes the temporary files synchronously.
func Compile(path, root string, args []string, compile func([]string) error, flags ...string) error {
	return CompilePackage(path, []string{root}, args, compile, flags...)
}

// CompilePackage checks file ownership, including nested replacements.
// Dependencies only opt in through the consuming project's active overlay.
func CompilePackage(path string, roots []string, args []string, compile func([]string) error, flags ...string) error {
	// Standard library packages cannot depend on the AOP runtime.
	if slices.Contains(args, "-std") {
		return compile(args)
	}
	var files []*source
	var cfg string
	for i, arg := range args {
		if arg == "-importcfg" && i+1 < len(args) {
			cfg = args[i+1]
		} else if p, ok := strings.CutPrefix(arg, "-importcfg="); ok {
			cfg = p
		}
		if !strings.HasSuffix(arg, ".go") || strings.HasPrefix(arg, "-") {
			continue
		}
		data, err := os.ReadFile(arg)
		if err != nil {
			return err
		}
		files = append(files, &source{path: arg, index: i, data: data})
	}
	u := &unit{fset: token.NewFileSet(), files: files}
	deps, err := imports(u.fset, cfg)
	if err != nil {
		return err
	}
	deps.flags = flags
	var targets []target
	var stamp []byte
	local, err := u.weavable(roots, deps.archives[RuntimePath] != "")
	if err != nil {
		return err
	}
	if !local {
		u.external, err = externalBinding(files, flags)
		if err != nil {
			return err
		}
	}
	weave := local || u.external != ""
	// An imported spec can export private advice and providers. Preserve
	// their bridges and invalidate callers without weaving dependency targets.
	specs := deps.archives[RuntimePath] != "" && slices.ContainsFunc(files, func(f *source) bool {
		return bytes.Contains(f.data, []byte("Annotate"))
	})
	if weave || specs {
		if err := u.check(path, deps); err != nil {
			// Go 1.28 separates compiler-private archives from public type data.
			// Retry only this format mismatch, with the same build selection.
			if !strings.Contains(err.Error(), "(compiler private)") {
				return err
			}
			if err := u.publicImports(path, flags); err != nil {
				return err
			}
		}
		if weave {
			targets, err = u.plan()
		} else {
			err = u.definitions(map[*ast.Ident]bool{})
		}
		if err != nil {
			return err
		}
		targets = slices.DeleteFunc(targets, func(t target) bool { return !t.woven() })
		stamp = u.pointStamp()
	} else {
		stamp, err = u.adviceStamp(path, deps)
		if err != nil {
			return err
		}
	}
	if len(targets) == 0 && stamp == nil {
		return compile(args)
	}
	dir, err := os.MkdirTemp("", "hf-aop-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	updated := slices.Clone(args)
	if len(targets) > 0 || len(u.exports) > 0 || len(u.bridges()) > 0 {
		if err := u.emit(dir, &updated, targets); err != nil {
			return err
		}
	}
	if stamp != nil {
		file := filepath.Join(dir, "hf_point_inputs.go")
		if err := os.WriteFile(file, stamp, 0600); err != nil {
			return err
		}
		updated = append(updated, file)
	}
	return compile(trimPaths(updated, dir))
}

func (u *unit) weavable(roots []string, direct bool) (bool, error) {
	if len(roots) == 0 || !slices.ContainsFunc(u.files, func(f *source) bool {
		return marked(f.data) || direct && bytes.Contains(f.data, []byte("With"))
	}) {
		return false, nil
	}
	// A virtual overlay file may sort ahead of the module's own sources.
	for _, root := range roots {
		for _, f := range u.files {
			if ok, err := inModule(root, f.path, f.data); ok || err != nil {
				return ok, err
			}
		}
	}
	return false, nil
}

// A Point parameter can be an alias exported by a facade. The runtime
// then need not occur in the source or the direct imports. Check signatures
// only, without weaving or validating unrelated dependency function bodies.
func (u *unit) adviceStamp(path string, deps *dependencies) ([]byte, error) {
	if len(deps.archives) == 0 || !slices.ContainsFunc(u.files, func(f *source) bool {
		return bytes.Contains(f.data, []byte("func"))
	}) {
		return nil, nil
	}
	var trees []*ast.File
	for _, f := range u.files {
		tree, err := parser.ParseFile(u.fset, f.path, f.data, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		trees = append(trees, tree)
	}
	if !mayExportPoint(trees) {
		return nil, nil
	}
	config := types.Config{Importer: deps, IgnoreFuncBodies: true}
	pkg, err := config.Check(path, u.fset, trees, nil)
	if err != nil {
		// A compiler-private archive can hide an alias. Preserve invalidation
		// conservatively and let the compiler diagnose actual source errors.
		return u.sourceStamp(trees[0].Name.Name), nil
	}
	u.pkg = pkg
	return u.pointStamp(), nil
}

// A caller's build action depends on the content of its imported archive.
// Point analysis also reads code that the compiler may optimize away. Give
// that input a compiler-only exported constant. Go 1.28 keys consumer builds
// on export data alone, so a private symbol no longer invalidates them.
func (u *unit) pointStamp() []byte {
	for _, name := range u.pkg.Scope().Names() {
		switch x := u.pkg.Scope().Lookup(name).(type) {
		case *types.TypeName:
			if x.IsAlias() {
				continue
			}
			// An exported variable can expose methods of a private type.
			for fn := range x.Type().(*types.Named).Methods() {
				if fn.Exported() && mayTakePoint(fn.Signature()) {
					return u.sourceStamp(u.pkg.Name())
				}
			}
		case *types.Func:
			if x.Exported() && pointParam(x.Signature()) >= 0 {
				return u.sourceStamp(u.pkg.Name())
			}
		case *types.Var:
			if x.Exported() && len(u.specs[x]) > 0 {
				return u.sourceStamp(u.pkg.Name())
			}
		}
	}
	return nil
}

// A generic receiver can specialize parameters to Point and results to error.
func mayTakePoint(sig *types.Signature) bool {
	if sig.RecvTypeParams().Len() > 0 {
		return sig.Params().Len() > 0 && sig.Results().Len() <= 1
	}
	return pointParam(sig) >= 0
}

func (u *unit) sourceStamp(pkg string) []byte {
	h := sha256.New()
	for _, f := range u.files {
		fmt.Fprintf(h, "%d:", len(f.data))
		h.Write(f.data)
	}
	return fmt.Appendf(nil, "package %s\nconst HF_AOP_Stamp_%x = 0\n", pkg, h.Sum(nil))
}

var escapedMarkers = [][]byte{
	[]byte("Annotate"), []byte("Tag"), []byte("Before"), []byte("After"), []byte("Around"), []byte("Use"), []byte("Match"), []byte("With"),
}

func hasDirectiveBytes(data []byte) bool {
	return bytes.Contains(data, []byte("//hyperf:before")) || bytes.Contains(data, []byte("//hyperf:aspect")) || bytes.Contains(data, []byte("//hyperf:repeat"))
}

func marked(data []byte) bool {
	// Bind must be a Go identifier even with escaped import paths. Symbol
	// resolution below distinguishes unrelated calls.
	if hasDirectiveBytes(data) || bytes.Contains(data, []byte("Bind")) || bytes.Contains(data, []byte(RuntimePath)) {
		return true
	}
	if bytes.IndexByte(data, '\\') < 0 {
		return false
	}
	return slices.ContainsFunc(escapedMarkers, func(marker []byte) bool {
		return bytes.Contains(data, marker)
	})
}

// HasDirective reports whether data contains a compile-time AOP directive.
func HasDirective(data []byte) bool { return hasDirectiveBytes(data) }

// HasUsage reports whether any Go source file under dir (stopping at nested
// module boundaries and skipped directories) references compile-time AOP.
func HasUsage(dir string, includeTests bool) (bool, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false, err
	}
	found := false
	err = filepath.WalkDir(resolved, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path != resolved && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission)) {
				return nil
			}
			return err
		}
		if path == resolved {
			return nil
		}
		if d.IsDir() {
			if SkipScopeDir(d.Name()) || d.Name() == "testdata" || strings.HasPrefix(d.Name(), "_") {
				return filepath.SkipDir
			}
			if info, err := os.Stat(filepath.Join(path, "go.mod")); err == nil && !info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || (!includeTests && strings.HasSuffix(name, "_test.go")) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if hasDirectiveBytes(data) || bytes.Contains(data, []byte(RuntimePath)) {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found, err
}

// Avoid loading import archives for ordinary functions. A bare identifier
// can only refer to the runtime Point through an alias or a dot import.
func mayExportPoint(files []*ast.File) bool {
	var bare, alias bool
	for _, file := range files {
		for _, d := range file.Decls {
			switch decl := d.(type) {
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						alias = alias || s.Assign.IsValid()
					case *ast.ImportSpec:
						alias = alias || s.Name != nil && s.Name.Name == "."
					}
				}
			case *ast.FuncDecl:
				if !decl.Name.IsExported() || decl.Type.Results.NumFields() > 1 {
					continue
				}
				// Point is the first parameter or follows context.Context.
				params := decl.Type.Params.List
				for _, p := range params[:min(2, len(params))] {
					switch ast.Unparen(p.Type).(type) {
					case *ast.Ident:
						if genericReceiver(decl.Recv) {
							return true // receiver type parameters may stand for Point
						}
						bare = true
					case *ast.SelectorExpr, *ast.IndexExpr, *ast.IndexListExpr:
						return true
					}
				}
			}
		}
	}
	return bare && alias
}

func genericReceiver(recv *ast.FieldList) bool {
	if recv.NumFields() == 0 {
		return false
	}
	t := ast.Unparen(recv.List[0].Type)
	if p, ok := t.(*ast.StarExpr); ok {
		t = p.X
	}
	_, generic := unwrapInstantiation(t)
	return generic
}

// SkipScopeDir reports directory names excluded from module-ownership checks
// and -V=full cache scope hashing.
func SkipScopeDir(name string) bool {
	return name == "vendor" || name == "node_modules" || strings.HasPrefix(name, ".")
}

// HashModuleScope writes a deterministic digest input for root's ownership
// boundary: root go.mod directives referencing module (or its subpaths) plus
// sorted relative paths of top-level nested go.mod directories under root.
// Unrelated third-party dependencies and comments are excluded so GOCACHE
// remains warm while nested module split/merge invalidates accurately.
func HashModuleScope(w io.Writer, module, root string) error {
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	root = resolved
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return err
	}
	prefix := module + "/"
	for line := range strings.Lines(string(data)) {
		code, _, _ := strings.Cut(line, "//")
		fields := strings.Fields(code)
		if len(fields) == 0 || fields[0] == "module" {
			continue
		}
		if slices.ContainsFunc(fields, func(f string) bool {
			tok := strings.Trim(f, "\"`")
			return tok == module || strings.HasPrefix(tok, prefix)
		}) {
			norm := strings.Join(fields, " ")
			if _, err := fmt.Fprintf(w, "mod:%d:%s\n", len(norm), norm); err != nil {
				return err
			}
		}
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path != root && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission)) {
				return nil
			}
			return err
		}
		if path == root {
			return nil
		}
		isDir := d.IsDir()
		if !isDir {
			if d.Type()&fs.ModeSymlink == 0 {
				return nil
			}
			if target, err := os.Stat(path); err != nil || !target.IsDir() {
				return nil
			}
		}
		if SkipScopeDir(d.Name()) {
			if isDir {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := os.Stat(filepath.Join(path, "go.mod"))
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
				return nil
			}
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(rel)
		if _, err := fmt.Fprintf(w, "submod:%d:%s\n", len(slash), slash); err != nil {
			return err
		}
		if isDir {
			return filepath.SkipDir
		}
		return nil
	})
}

func originalPath(file string, data []byte) string {
	// Both cmd/cgo and cmd/cover stage inputs outside the module.
	if strings.HasSuffix(file, ".cgo1.go") {
		data, _ = bytes.CutPrefix(data, []byte("// Code generated by cmd/cgo; DO NOT EDIT.\n\n"))
	}
	if (strings.HasSuffix(file, ".cover.go") || strings.HasSuffix(file, ".cgo1.go")) && bytes.HasPrefix(data, []byte("//line ")) {
		line, _, _ := bytes.Cut(data, []byte("\n"))
		file = strings.TrimSuffix(string(line[len("//line "):]), ":1:1")
	}
	return file
}

func inModule(root, file string, data []byte) (bool, error) {
	file = originalPath(file, data)
	owner, err := os.Stat(filepath.Join(root, "go.mod"))
	if err != nil {
		return false, err
	}
	if owner.IsDir() {
		return false, fmt.Errorf("%s: go.mod is a directory", root)
	}
	dir, err := filepath.Abs(filepath.Dir(file))
	if err != nil {
		return false, err
	}
	for {
		mod, err := os.Stat(filepath.Join(dir, "go.mod"))
		if err == nil && !mod.IsDir() {
			return os.SameFile(mod, owner), nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		parent := filepath.Dir(dir)
		if dir == parent || SkipScopeDir(filepath.Base(dir)) {
			return false, nil
		}
		dir = parent
	}
}

// Strip the staging directory from the archive while preserving the
// caller's rewrites for original sources and //line directives.
func trimPaths(args []string, dir string) []string {
	rule := dir + "=>"
	for i, arg := range args {
		switch {
		case arg == "-trimpath" && i+1 < len(args):
			args[i+1] = rule + ";" + args[i+1]
			return args
		case strings.HasPrefix(arg, "-trimpath="):
			args[i] = "-trimpath=" + rule + ";" + strings.TrimPrefix(arg, "-trimpath=")
			return args
		}
	}
	return slices.Insert(args, 0, "-trimpath", rule)
}

// Reuse the exact archives selected by cmd/go for this test variant, platform
// and build tags. The compiler proxy must not resolve imports on its own.
func (u *unit) check(path string, deps *dependencies) error {
	u.deps = deps
	for _, f := range u.files {
		tree, err := parser.ParseFile(u.fset, f.path, f.data, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		f.syntax = tree
	}
	return u.typecheck(path)
}

func (u *unit) typecheck(path string) error {
	var trees []*ast.File
	for _, f := range u.files {
		trees = append(trees, f.syntax)
	}
	arch := os.Getenv("GOARCH")
	if arch == "" {
		arch = runtime.GOARCH
	}
	u.info = types.Info{
		Defs:       map[*ast.Ident]types.Object{},
		Implicits:  map[ast.Node]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
		Uses:       map[*ast.Ident]types.Object{},
		Types:      map[ast.Expr]types.TypeAndValue{},
		Instances:  map[*ast.Ident]types.Instance{},
	}
	u.sizes = types.SizesFor("gc", arch)
	if u.sizes == nil {
		return fmt.Errorf("unsupported GOARCH %q", arch)
	}
	config := types.Config{Importer: u.deps, Sizes: u.sizes}
	pkg, err := config.Check(path, u.fset, trees, &u.info)
	u.pkg = pkg
	return err
}

func imports(fset *token.FileSet, cfg string) (*dependencies, error) {
	paths := map[string]string{}
	aliases := map[string]string{}
	if cfg != "" {
		data, err := os.ReadFile(cfg)
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(data)) {
			key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
			name, path, _ := strings.Cut(value, "=")
			switch key {
			case "packagefile":
				paths[name] = path
			case "importmap":
				aliases[name] = path
			}
		}
	}
	return newDependencies(fset, paths, aliases), nil
}

func archiveImporter(fset *token.FileSet, paths, aliases map[string]string) types.Importer {
	return importer.ForCompiler(fset, "gc", func(name string) (io.ReadCloser, error) {
		if mapped := aliases[name]; mapped != "" {
			name = mapped
		}
		file, ok := paths[name]
		if !ok {
			return nil, fmt.Errorf("no compiler archive for %q", name)
		}
		return os.Open(filepath.Clean(file))
	})
}

func (u *unit) errorf(pos token.Pos, format string, args ...any) error {
	return fmt.Errorf("%s: %s", u.fset.Position(pos), fmt.Sprintf(format, args...))
}
