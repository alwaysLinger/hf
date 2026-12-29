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
		if p.loaded[core+"config"].Scope().Lookup("Decode") == nil {
			return fmt.Errorf("options requires a runtime with config.Decode")
		}
		p.providers = append(p.providers, a)
	default:
		return fmt.Errorf("unsupported type directive %q", a.Kind)
	}
	return nil
}

func (a *item) entrySignature() error {
	p, r := a.sig.Params(), a.sig.Results()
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
	} else if p.Len() < 3 || key(p.At(0).Type()) != "context.Context" || key(p.At(1).Type()) != "string" || !record(p.At(2).Type()) || r.Len() != 1 || key(r.At(0).Type()) != "error" {
		return fmt.Errorf("job needs (context.Context, string, Payload, ...deps) error with an exported struct record")
	}
	return nil
}

// The transport occupies dependency zero. Only handler parameters may be scoped.
func (p *Plan) requireService(a *item, want string) error {
	for _, d := range append(append([]*item(nil), p.builtins...), p.providers...) {
		if d.Scoped || d.Lazy {
			continue
		}
		ptr, ok := types.Unalias(d.typ).(*types.Pointer)
		if !ok || "*"+key(ptr.Elem()) != want {
			continue
		}
		a.Inputs = append(a.Inputs, want+" <- "+d.Symbol)
		a.deps = append(a.deps, dependency{service: d})
		return nil
	}
	return &MissingBindingError{Source: a.Source, Type: want}
}
