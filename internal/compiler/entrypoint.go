package compiler

import (
	"fmt"
	"go/types"
	"regexp"
	"strings"
)

// These declarations share the same dependency resolver as routes and commands.
// The transport is resolved explicitly, so existing application providers win.
const rpcTransport = "*" + core + "rpc.Server"
const jobTransport = "*" + core + "queue.Registry"

var optionPath = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*(\.[a-z][a-z0-9]*(_[a-z0-9]+)*)*$`)

func (p *Plan) addType(a *item, obj types.Object) error {
	n, ok := obj.Type().(*types.Named)
	if !ok || n.TypeParams().Len() > 0 {
		return fmt.Errorf("%s requires a named concrete struct", a.Kind)
	}
	if _, ok := n.Underlying().(*types.Struct); !ok {
		return fmt.Errorf("%s must be a struct", a.Kind)
	}
	a.typ = types.NewPointer(n)
	switch a.Kind {
	case "inject":
		if err := a.injectFields(n.Underlying().(*types.Struct)); err != nil {
			return err
		}
		p.providers = append(p.providers, a)
	case "event":
		if len(a.Arguments) != 0 {
			return fmt.Errorf("event takes no arguments")
		}
		p.events = append(p.events, a)
	case "options":
		if len(a.Arguments) != 1 || !optionPath.MatchString(a.Arguments[0]) {
			return fmt.Errorf("options requires one dotted snake_case configuration path")
		}
		if !p.runtime.decode {
			return fmt.Errorf("options requires a runtime with config.Decode")
		}
		p.providers = append(p.providers, a)
	default:
		return fmt.Errorf("unsupported type directive %q", a.Kind)
	}
	return nil
}

// The fixed parameters and transport belong to the entry protocol. Everything
// else is an application dependency resolved against this same signature.
type entrypoint struct {
	fixed         int
	transport     string
	input, output types.Type
}

// A private alias can appear in an exported signature but cannot be named
// by wired. Stop at a public alias: it may expose an internal implementation.
func accessibleType(t types.Type) types.Type {
	switch v := t.(type) {
	case *types.Alias:
		if v.Obj().Pkg() != nil && !v.Obj().Exported() {
			return accessibleType(v.Rhs())
		}
	case *types.Pointer:
		if elem := accessibleType(v.Elem()); elem != v.Elem() {
			return types.NewPointer(elem)
		}
	}
	return t
}

func pointerKey(t types.Type) string {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		return "*" + key(p.Elem())
	}
	return ""
}

func (a *item) entryName() string {
	return a.Kind + " " + strings.Join(a.Arguments, " ")
}

func (a *item) entrySignature(runtime runtimeCapabilities) error {
	p, r := a.sig.Params(), a.sig.Results()
	e := &entrypoint{fixed: 2}
	switch a.Kind {
	case "route":
		e.fixed = 1
		if len(a.Arguments) != 2 || !strings.HasPrefix(a.Arguments[1], "/") || p.Len() < 1 || pointerKey(p.At(0).Type()) != "*net/http.Request" || r.Len() != 2 || key(r.At(0).Type()) != core+"web.Response" || key(r.At(1).Type()) != "error" {
			return fmt.Errorf("route needs METHOD /path and (*http.Request, ...deps) (web.Response,error)")
		}
	case "command":
		if len(a.Arguments) == 0 || a.Arguments[0] == "serve" || p.Len() < 2 || key(p.At(0).Type()) != "context.Context" || !types.Identical(p.At(1).Type(), types.NewSlice(types.Typ[types.String])) || r.Len() != 2 || key(r.At(0).Type()) != "string" || key(r.At(1).Type()) != "error" {
			return fmt.Errorf("command needs a non-reserved name and (context.Context, []string, ...deps) (string,error)")
		}
		for _, word := range a.Arguments {
			if strings.Contains(word, ":") || strings.HasPrefix(word, "-") {
				return fmt.Errorf("invalid command word %q (use spaces between words, without colons or leading dashes)", word)
			}
		}
		// Resolution, the manifest and app.Commands all use one canonical key.
		a.Arguments = []string{strings.Join(a.Arguments, " ")}
	case "rpc", "job":
		if len(a.Arguments) != 1 || len(a.Arguments[0]) > 255 || strings.ContainsRune(a.Arguments[0], 0) {
			return fmt.Errorf("%s requires one name of up to 255 bytes", a.Kind)
		}
		record := func(t types.Type) bool {
			n, ok := types.Unalias(t).(*types.Named)
			if !ok || !n.Obj().Exported() || n.TypeParams().Len() != 0 {
				return false
			}
			_, ok = n.Underlying().(*types.Struct)
			return ok
		}
		if a.Kind == "rpc" {
			if p.Len() < 2 || key(p.At(0).Type()) != "context.Context" || !record(p.At(1).Type()) || r.Len() != 2 || !record(r.At(0).Type()) || key(r.At(1).Type()) != "error" {
				return fmt.Errorf("rpc needs (context.Context, Input, ...deps) (Output, error) with exported struct records")
			}
			e.transport = rpcTransport
			e.input, e.output = accessibleType(p.At(1).Type()), accessibleType(r.At(0).Type())
		} else {
			if p.Len() < 3 || key(p.At(0).Type()) != "context.Context" || key(p.At(1).Type()) != "string" || !record(p.At(2).Type()) || r.Len() != 1 || key(r.At(0).Type()) != "error" {
				return fmt.Errorf("job needs (context.Context, string, Payload, ...deps) error with an exported struct record")
			}
			e.fixed, e.transport = 3, jobTransport
			e.input = accessibleType(p.At(2).Type())
		}
	}
	if e.transport != "" && !runtime.invocation {
		return fmt.Errorf("%s needs a framework runtime with invocation scopes", a.Kind)
	}
	if e.transport == jobTransport && runtime.jobPrefix != "" && strings.HasPrefix(a.Arguments[0], runtime.jobPrefix) {
		return fmt.Errorf("job prefix %q is reserved for traced jobs, choose another job name", runtime.jobPrefix)
	}
	a.entry = e
	return nil
}

// The transport occupies dependency zero. Only handler parameters may be scoped.
func (p *Plan) requireService(a *item, want string) error {
	for _, d := range append(append([]*item(nil), p.builtins...), p.providers...) {
		if d.Scoped || d.Lazy {
			continue
		}
		if pointerKey(d.typ) != want {
			continue
		}
		a.Inputs = append(a.Inputs, want+" <- "+d.Symbol)
		a.deps = append(a.deps, dependency{service: d})
		return nil
	}
	return &MissingBindingError{Source: a.Source, Type: want}
}
