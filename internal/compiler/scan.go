// Package compiler discovers active Go files below modules/ and explicit component imports.
package compiler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/hyperf/hf/config/provider"
	"github.com/hyperf/hf/internal/aopcomments"
	"github.com/hyperf/hf/weaving"
)

const core = "github.com/hyperf/hf/"
const marker = aopcomments.Prefix
const providerPackage = "config/provider"

// ErrMissingProvider identifies a resolved runtime that predates the
// configuration package move. It is distinct from a failed download.
var ErrMissingProvider = errors.New("HF runtime lacks config/provider: use a matching CLI and runtime, then run hf generate")

// A binding still depends on the selected constructor, even when the
// lookup key is an independently cached interface. Keep both on the edge.
type dependency struct {
	service  *item
	separate bool
	inScope  bool
}

type item struct {
	Kind              string `json:"kind"`
	Symbol            string `json:"symbol"`
	Source            string `json:"source"`
	Priority          int    `json:"priority,omitempty"`
	Mount             string `json:"mount,omitempty"`
	ConfigError       bool   `json:"config_error,omitempty"`
	StartupContext    bool   `json:"startup_context,omitempty"`
	Profile           bool   `json:"profile,omitempty"`
	Lazy              bool   `json:"lazy,omitempty"`
	Scoped            bool   `json:"scoped,omitempty"`
	Binding           string `json:"binding,omitempty"`
	Separate          bool   `json:"separate,omitempty"`
	bound             types.Type
	Arguments         []string `json:"arguments,omitempty"`
	Inputs            []string `json:"inputs,omitempty"`
	Matches           []string `json:"matches,omitempty"`
	packagePath, name string
	sig               *types.Signature
	entry             *entrypoint
	registration      serviceKey
	module            string
	component         bool
	typ               types.Type
	fields            []*types.Var
	deps              []dependency
	state             int
}
type Plan struct {
	Format       string   `json:"format"`
	Entries      []*item  `json:"entries"`
	Components   []string `json:"components,omitempty"`
	Construction []string `json:"construction"`
	builtins     []*item
	providers    []*item
	events       []*item
	commands     []CommandHelp
	sorted       []*item
	aliases      map[string][]string
	runtime      runtimeCapabilities

	Catalog  map[string]ComponentInfo `json:"-"`
	Warnings []string                 `json:"-"`
}

// SourcePackage describes one package selected by go list for this build.
type SourcePackage struct {
	ImportPath, Dir, Name, Export string
	GoFiles, CgoFiles, Imports    []string
	Module                        *moduleInfo
}

// Files returns the active, original sources, before cgo preprocessing.
func (u SourcePackage) Files() []string {
	return slices.Concat(u.GoFiles, u.CgoFiles)
}

// Resolve capabilities from the target application once. Bundled applications
// can have older providers and kernels than the CLI generating their assembly.
type runtimeCapabilities struct {
	buildContext, componentContext, commandPaths                  bool
	componentProfile, decode, resources, bindSeparate, invocation bool
	jobPrefix                                                     string
}

func detectRuntime(loaded map[string]*types.Package, invocation bool) runtimeCapabilities {
	has := func(pkg, name string) bool { return loaded[core+pkg].Scope().Lookup(name) != nil }
	contextual := has("kernel", "BuildContext")
	var jobPrefix string
	if wire := loaded[core+"internal/jobwire"]; wire != nil {
		if prefix, ok := wire.Scope().Lookup("Prefix").(*types.Const); ok && prefix.Val().Kind() == constant.String {
			jobPrefix = constant.StringVal(prefix.Val())
		}
	}
	return runtimeCapabilities{
		buildContext:     contextual,
		componentContext: contextual && has(providerPackage, "AssembleContext"),
		commandPaths:     has("kernel", "ResolveCommand"),
		componentProfile: has("config", "LoadProfileWithComponents"),
		decode:           has("config", "Decode"),
		resources:        has("di", "ProvideResource"),
		bindSeparate:     has("di", "BindSeparate"),
		invocation:       invocation,
		jobPrefix:        jobPrefix,
	}
}

// UsesProfile reports whether the application opts into layered startup
// configuration. Inspecting the plan never reads files or calls providers.
func (p *Plan) UsesProfile() bool {
	return slices.ContainsFunc(p.Entries, func(a *item) bool { return a.Profile })
}

// SupportsCommandPaths reports whether the project's runtime can dispatch
// multi-word command names without compatibility code in the build overlay.
func (p *Plan) SupportsCommandPaths() bool {
	return p.runtime.commandPaths
}

func run(root string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	var errout bytes.Buffer
	cmd.Stderr = &errout
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w\n%s", args[0], err, errout.String())
	}
	return out, nil
}

// Diagnose version skew only if Go resolved an installed module. A proxy
// failure or compilation error must keep its original diagnostic.
func missingProvider(root string) bool {
	dir, err := run(root, "list", "-mod=readonly", "-m", "-f", "{{.Dir}}", strings.TrimSuffix(core, "/"))
	base := strings.TrimSpace(string(dir))
	if err != nil || !filepath.IsAbs(base) {
		return false
	}
	if _, err := os.Stat(filepath.Join(base, "go.mod")); err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(base, providerPackage))
	return os.IsNotExist(err)
}

func list(root string, compiled bool) ([]SourcePackage, error) {
	fields := "-json=ImportPath,Dir,Name,GoFiles,CgoFiles,Export,Module"
	if compiled {
		fields += ",Imports"
	}
	args := []string{"list", "-deps", fields}
	if compiled {
		args = append(args, "-export", core+"config", core+"event", core+"di", core+"web", core+"kernel", core+providerPackage)
	}
	args = append(args, "./modules/...")
	out, err := run(root, args...)
	if err != nil {
		if strings.Contains(err.Error(), core+providerPackage) && missingProvider(root) {
			return nil, ErrMissingProvider
		}
		return nil, err
	}
	var units []SourcePackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var u SourcePackage
		if err = dec.Decode(&u); err != nil {
			return nil, err
		}
		if compiled || u.local(root) {
			units = append(units, u)
		}
	}
	if compiled {
		sort.Slice(units, func(i, j int) bool { return units[i].ImportPath < units[j].ImportPath })
	}
	return units, nil
}
func key(t types.Type) string {
	return types.TypeString(accessibleType(types.Unalias(t)), func(p *types.Package) string { return p.Path() })
}
func scan(root string) (*Plan, error) {
	units, err := list(root, true)
	if err != nil {
		return nil, err
	}
	exports := map[string]string{}
	var framework string
	var queueWire bool
	for _, u := range units {
		exports[u.ImportPath] = u.Export
		switch u.ImportPath {
		case core + "config":
			framework = u.Module.version()
		case core + "queue":
			queueWire = slices.Contains(u.Imports, core+"internal/jobwire")
		}
	}
	fs := token.NewFileSet()
	imp := importer.ForCompiler(fs, "gc", func(p string) (io.ReadCloser, error) {
		path, ok := exports[p]
		if !ok {
			return nil, fmt.Errorf("no export for %s", p)
		}
		return os.Open(path)
	})
	plan := &Plan{Catalog: map[string]ComponentInfo{}, Format: "hf/v1", aliases: map[string][]string{}}
	loaded := map[string]*types.Package{}
	packages := []string{"config", "event", "di", "web", "kernel", providerPackage}
	// Read reserved names from the target queue's own wire dependency.
	// Older queues can coexist with other packages importing jobwire.
	if queueWire {
		packages = append(packages, "internal/jobwire")
	}
	for _, mod := range packages {
		pkg, err := imp.Import(core + mod)
		if err != nil {
			return nil, err
		}
		loaded[core+mod] = pkg
	}
	plan.runtime = detectRuntime(loaded, exports[core+"invocation"] != "")
	for _, b := range [][2]string{{"config", "Repository"}, {"event", "NamedDispatcher"}, {"kernel", "Lifecycle"}} {
		obj := loaded[core+b[0]].Scope().Lookup(b[1])
		// Existing offline projects can still carry a pre-lifecycle runtime.
		if obj == nil && b[0] == "kernel" {
			continue
		}
		plan.builtins = append(plan.builtins, &item{Kind: "builtin", Symbol: b[0] + "." + b[1], typ: types.NewPointer(obj.Type())})
	}
	origins, err := components(root, units)
	if err != nil {
		return nil, err
	}
	unwoven, err := unwovenBindings(root, units, origins)
	if err != nil {
		return nil, err
	}
	for _, binding := range unwoven {
		if binding.Required {
			return nil, errors.New(binding.Message)
		}
		plan.Warnings = append(plan.Warnings, binding.Message)
	}
	var profileSource string
	for _, u := range units {
		local := u.local(root)
		origin, external := origins[u.ImportPath]
		if !local && !external {
			continue
		}
		rel, _ := filepath.Rel(root, u.Dir)
		if external {
			if local {
				return nil, fmt.Errorf("%s: component %s is already scanned under modules/", origin, u.ImportPath)
			}
			rel = u.ImportPath
			plan.Components = append(plan.Components, u.ImportPath)
			delete(origins, u.ImportPath)
		}
		start := len(plan.Entries)
		if u.Name == "main" {
			return nil, fmt.Errorf("%s: modules cannot be main packages", rel)
		}
		pkg, e := imp.Import(u.ImportPath)
		if e != nil {
			return nil, e
		}
		files := u.Files()
		sort.Strings(files)
		for _, name := range files {
			if name == "zz_hyperf_weave.gen.go" {
				continue
			}
			path := filepath.Join(u.Dir, name)
			f, e := parser.ParseFile(fs, path, nil, parser.ParseComments)
			if e != nil {
				return nil, e
			}
			consumed, e := aopcomments.Filter(f)
			if e != nil {
				return nil, fmt.Errorf("%s: %w", path, e)
			}
			for _, decl := range f.Decls {
				var doc *ast.CommentGroup
				var id string
				var method, isType bool
				switch d := decl.(type) {
				case *ast.FuncDecl:
					doc = d.Doc
					id = d.Name.Name
					method = d.Recv != nil
				case *ast.GenDecl:
					if d.Tok == token.IMPORT && d.Doc != nil {
						for _, c := range d.Doc.List {
							if componentDirective(c.Text) {
								consumed[c] = true
							}
						}
					}
					if d.Tok != token.TYPE {
						continue
					}
					doc = d.Doc
					isType = true
					if len(d.Specs) == 1 {
						id = d.Specs[0].(*ast.TypeSpec).Name.Name
					}
				default:
					continue
				}
				pos := fs.Position(decl.Pos())
				source := filepath.ToSlash(filepath.Join(rel, name)) + ":" + strconv.Itoa(pos.Line)
				var tags [][]string
				if doc != nil {
					for _, c := range doc.List {
						if consumed[c] {
							continue
						}
						if tag, ok := strings.CutPrefix(c.Text, marker); ok {
							consumed[c] = true
							fields := strings.Fields(tag)
							if len(fields) == 0 {
								return nil, fmt.Errorf("%s: empty directive", source)
							}
							if !isType && (fields[0] == "before" || fields[0] == "aspect") {
								// Validated and woven by internal/aopcompiler.
								continue
							}
							tags = append(tags, fields)
						}
					}
				}
				if len(tags) == 0 && !method && !isType {
					switch {
					case id == "ConfigProvider":
						tags = append(tags, []string{"config"})
					case strings.HasPrefix(id, "New") && len(id) > 3:
						obj := pkg.Scope().Lookup(id)
						if obj != nil {
							sig := obj.Type().(*types.Signature)
							if sig.Results().Len() > 0 {
								t := sig.Results().At(0).Type()
								if ptr, ok := t.(*types.Pointer); ok {
									t = ptr.Elem()
								}
								if n, ok := t.(*types.Named); ok && n.Obj().Name() == id[3:] {
									tags = append(tags, []string{"provide"})
								}
							}
						}
					}
				}
				if len(tags) == 0 {
					continue
				}
				if len(tags) > 1 && tags[0][0] != "listen" {
					return nil, fmt.Errorf("%s: conflicting directives", source)
				}
				for _, fields := range tags {
					if len(tags) > 1 && fields[0] != "listen" {
						return nil, fmt.Errorf("%s: conflicting directives", source)
					}
					if fields[0] == "ignore" {
						continue
					}
					a := &item{Source: source, Kind: fields[0], Arguments: fields[1:], Symbol: u.ImportPath + "." + id, packagePath: u.ImportPath, name: id}
					if u.Module != nil {
						a.module = u.Module.Path
					}
					a.component = external
					if method && a.Kind == "weave" {
						plan.Entries = append(plan.Entries, a)
						continue
					}
					if id == "" || method || !token.IsExported(id) {
						return nil, fmt.Errorf("%s: directive requires an exported top-level declaration", source)
					}
					obj := pkg.Scope().Lookup(id)
					if obj == nil {
						return nil, fmt.Errorf("%s: %s not exported", source, id)
					}
					if isType {
						if err := plan.addType(a, obj); err != nil {
							return nil, fmt.Errorf("%s: %w", source, err)
						}
					} else {
						fn, ok := obj.(*types.Func)
						if !ok {
							return nil, fmt.Errorf("%s: expected a function", source)
						}
						a.sig = fn.Signature()
						if e := checkSignature(a, plan.runtime); e != nil {
							return nil, fmt.Errorf("%s: %w", source, e)
						}
						if a.Kind == "command" {
							help, err := readCommandHelp(a.Arguments[0], doc, consumed)
							if err != nil {
								return nil, fmt.Errorf("%s: %w", source, err)
							}
							plan.commands = append(plan.commands, help)
						}
						if a.componentConfig() && !plan.runtime.componentContext {
							return nil, fmt.Errorf("%s: config provider requires a runtime with provider.AssembleContext and kernel.BuildContext", source)
						}
						if a.Profile {
							if external {
								return nil, fmt.Errorf("%s: external component cannot enable config profile (imported at %s)", source, origin)
							}
							if profileSource != "" {
								return nil, fmt.Errorf("%s: duplicate config profile, first %s", source, profileSource)
							}
							profileSource = source
						}
						if a.Kind == "bind" {
							if e := a.contract(pkg); e != nil {
								return nil, fmt.Errorf("%s: %w", source, e)
							}
							if a.Separate && !plan.runtime.bindSeparate {
								return nil, fmt.Errorf("%s: separate binding requires a runtime with di.BindSeparate", source)
							}
						}
						if a.Kind == "provide" || a.Kind == "bind" {
							plan.providers = append(plan.providers, a)
						}
					}
					plan.Entries = append(plan.Entries, a)
				}
			}
			for _, group := range f.Comments {
				for _, c := range group.List {
					if tag := commandHelpTag(c.Text); tag != "" && !consumed[c] {
						return nil, fmt.Errorf("%s:%d: unattached %s requires a %scommand declaration", filepath.ToSlash(filepath.Join(rel, name)), fs.Position(c.Pos()).Line, tag, marker)
					}
					if strings.HasPrefix(c.Text, marker) && !consumed[c] {
						return nil, fmt.Errorf("%s:%d: unattached directive %s", filepath.ToSlash(filepath.Join(rel, name)), fs.Position(c.Pos()).Line, c.Text)
					}
				}
			}
		}
		if external {
			found := false
			var mount string
			checkWeave := slices.Contains(u.GoFiles, "zz_hyperf_weave.gen.go")
			for _, a := range plan.Entries[start:] {
				if a.Kind == "weave" {
					checkWeave = true
				}
				if a.Kind == "config" && a.name == "ConfigProvider" {
					found = true
					mount = a.Mount
				}
			}
			if !found {
				return nil, fmt.Errorf("%s: component %s needs ConfigProvider", origin, u.ImportPath)
			}
			info, err := describeComponent(pkg, u.Module.version(), framework, mount)
			if err != nil {
				return nil, fmt.Errorf("%s: component %s: %w", origin, u.ImportPath, err)
			}
			// Local origins are modules/.../file.go:line. Other origins use
			// import-path/file.go:line and identify the first marked parent.
			if !strings.HasPrefix(origin, "modules/") {
				info.ImportedBy = filepath.ToSlash(filepath.Dir(origin))
			}
			if u.Module != nil && u.Module.Replace != nil && u.Module.Replace.Version != "" {
				info.Replacement = u.Module.Replace.Path + "@" + u.Module.Replace.Version
			}
			plan.Catalog[u.ImportPath] = info
			if checkWeave {
				if len(u.CgoFiles) > 0 {
					return nil, fmt.Errorf("%s: component %s: weaving does not support cgo targets", origin, u.ImportPath)
				}
				if err := weaving.CheckComponent(root, u.Dir, files); err != nil {
					return nil, fmt.Errorf("%s: check component %s: %w", origin, u.ImportPath, err)
				}
			}
		}
	}
	if len(origins) != 0 {
		return nil, fmt.Errorf("unresolved component imports: %v", origins)
	}
	if len(plan.Entries) == 0 {
		return nil, fmt.Errorf("no active declarations under modules/")
	}
	if err := plan.validateCatalog(); err != nil {
		return nil, err
	}
	return plan, nil
}
func (a *item) componentConfig() bool { return a.Kind == "config" && (a.Mount != "" || a.ConfigError) }

func checkSignature(a *item, runtime runtimeCapabilities) error {
	s := a.sig
	p, r := s.Params(), s.Results()
	if s.TypeParams().Len() > 0 || s.Variadic() {
		return fmt.Errorf("variadic or generic function %s unsupported", a.name)
	}
	priority := false
	if a.Kind == "config" || a.Kind == "provide" || a.Kind == "listen" || a.Kind == "boot" {
		for _, v := range a.Arguments {
			if path, ok := strings.CutPrefix(v, "path="); ok && a.Kind == "config" {
				if a.Mount != "" || !provider.ValidMount(path) {
					return fmt.Errorf("invalid or duplicate config path")
				}
				a.Mount = path
				continue
			}
			if v == "profile" && a.Kind == "config" {
				if a.Profile {
					return fmt.Errorf("duplicate config profile option")
				}
				a.Profile = true
				continue
			}
			if (v == "lazy" || v == "scoped") && a.Kind == "provide" && !a.Lazy && !a.Scoped {
				a.Lazy = v == "lazy"
				a.Scoped = v == "scoped"
				continue
			}
			n, e := strconv.Atoi(v)
			if e != nil || priority {
				return fmt.Errorf("unexpected %s option %q", a.Kind, v)
			}
			a.Priority = n
			priority = true
		}
	}
	switch a.Kind {
	case "config":
		result := types.NewMap(types.Typ[types.String], types.Universe.Lookup("any").Type())
		a.ConfigError = r.Len() == 2 && key(r.At(1).Type()) == "error"
		a.StartupContext = p.Len() == 1 && key(p.At(0).Type()) == "context.Context"
		if (p.Len() != 0 && !(a.StartupContext && a.ConfigError)) || (r.Len() != 1 && !a.ConfigError) || !types.Identical(r.At(0).Type(), result) {
			return fmt.Errorf("ConfigProvider must be func() map[string]any, func() (map[string]any,error) or func(context.Context) (map[string]any,error)")
		}
	case "provide", "bind":
		if a.Scoped && (p.Len() == 0 || key(p.At(0).Type()) != "context.Context") {
			return fmt.Errorf("scoped constructor needs context.Context first")
		}
		if r.Len() == 0 || r.Len() > 3 || (r.Len() > 1 && key(r.At(r.Len()-1).Type()) != "error") || (r.Len() == 3 && key(r.At(1).Type()) != "func() error") {
			return fmt.Errorf("constructor must return T, (T,error) or (T,func()error,error)")
		}
		a.typ = accessibleType(r.At(0).Type())
		if !strings.HasPrefix(key(a.typ), "*") && !types.IsInterface(a.typ) {
			return fmt.Errorf("provide a pointer or named interface")
		}
	case "boot":
		if r.Len() != 1 || key(r.At(0).Type()) != "error" {
			return fmt.Errorf("boot must return error")
		}
	case "rpc", "job", "route", "command":
		return a.entrySignature(runtime)
	case "listen":
		if p.Len() < 2 || key(p.At(0).Type()) != "context.Context" || r.Len() != 1 || key(r.At(0).Type()) != "error" {
			return fmt.Errorf("listener needs (context.Context, event, ...deps) error")
		}
		a.typ = p.At(1).Type()
		if t, ok := a.typ.Underlying().(*types.Interface); ok && t.NumMethods() == 0 {
			return fmt.Errorf("empty listener interface")
		}
	default:
		return fmt.Errorf("unknown directive %s", a.Kind)
	}
	return nil
}
