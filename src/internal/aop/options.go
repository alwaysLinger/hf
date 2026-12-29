package aop

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type optionKind uint8

const (
	optConst optionKind = iota
	optFunc
	optMetaFunc
)

type optionForm uint8

const (
	optFormNone        optionForm = iota
	optFormLiteral                // scalar literal, e.g. "read"
	optFormLazyValue              // aop.LazyValue[T](lit)
	optFormCall                   // fn() or fn(meta)
	optFormLazyCall               // aop.LazyOf(fn) or aop.LazyOf(func() T { return fn(meta) })
	optFormFunc                   // fn passed directly to func() T or func(Meta) T
	optFormMetaClosure            // func() T { return fn(meta) }
)

// Both forms of declaration end here. A directive literal is untyped. With
// may carry a typed constant, whose type must survive signature checking.
// WithFunc and WithMetaFunc carry a zero-arg or Meta-arg provider expression.
type option struct {
	name     string
	kind     optionKind
	value    constant.Value
	typ      types.Type
	result   types.Type
	fn       *types.Func
	typeArgs []types.Type
	prov     *provider
}

func field(text string) (string, string) {
	text = strings.TrimSpace(text)
	if end := strings.IndexFunc(text, unicode.IsSpace); end >= 0 {
		return text[:end], strings.TrimSpace(text[end:])
	}
	return text, ""
}

func (h *hook) parseOptions(text string) error {
	priority := false
	for text != "" {
		name, tail, ok := strings.Cut(text, "=")
		if !ok || tail == "" {
			return fmt.Errorf("expected key=literal near %q", text)
		}
		var raw string
		if tail[0] == '"' || tail[0] == '`' {
			quoted, err := strconv.QuotedPrefix(tail)
			if err != nil {
				return fmt.Errorf("invalid string literal for %s", name)
			}
			raw = quoted
			rest := tail[len(raw):]
			r, _ := utf8.DecodeRuneInString(rest)
			if rest != "" && !unicode.IsSpace(r) {
				return fmt.Errorf("expected whitespace after %s", name)
			}
			text = strings.TrimSpace(rest)
		} else {
			raw, text = field(tail)
			if raw == "" || !strings.HasPrefix(tail, raw) {
				return fmt.Errorf("expected literal after %s=", name)
			}
		}
		if name == "priority" {
			if priority {
				return fmt.Errorf("duplicate priority")
			}
			n, err := strconv.Atoi(raw)
			if err != nil {
				return fmt.Errorf("expected priority=<integer>")
			}
			h.priority = n
			priority = true
			continue
		}
		v := parseLiteral(raw)
		if v == nil || v.Kind() == constant.Unknown {
			return fmt.Errorf("expected Go literal for %s, got %q", name, raw)
		}
		if err := h.addOption(option{name: name, kind: optConst, value: v}); err != nil {
			return err
		}
	}
	return nil
}

// Never paste directive text into a wrapper. Only a single literal, optionally
// signed, can become a Go constant. Expressions belong in a Go declaration.
func parseLiteral(raw string) constant.Value {
	if raw == "true" || raw == "false" {
		return constant.MakeBool(raw == "true")
	}
	sign := token.ILLEGAL
	if raw[0] == '+' || raw[0] == '-' {
		sign = token.ADD
		if raw[0] == '-' {
			sign = token.SUB
		}
		raw = raw[1:]
	}
	expr, err := parser.ParseExpr(raw)
	lit, ok := expr.(*ast.BasicLit)
	if err != nil || !ok || lit.Value != raw {
		return nil
	}
	switch lit.Kind {
	case token.INT, token.FLOAT:
		v := constant.MakeFromLiteral(raw, lit.Kind, 0)
		if sign != token.ILLEGAL {
			v = constant.UnaryOp(sign, v, 0)
		}
		return v
	case token.STRING:
		if sign == token.ILLEGAL {
			return constant.MakeFromLiteral(raw, lit.Kind, 0)
		}
	}
	return nil
}

func (h *hook) addOption(o option) error {
	if !token.IsIdentifier(o.name) || o.name == "_" || o.name == "priority" {
		return fmt.Errorf("invalid option name %q", o.name)
	}
	for _, prev := range h.options {
		if o.name == prev.name {
			return fmt.Errorf("duplicate option %q", o.name)
		}
	}
	h.options = append(h.options, o)
	return nil
}

// The generated argument is a fresh literal. Use the target architecture's
// widths, even if the tool itself runs on a different architecture.
func (u *unit) literal(o option, typ types.Type) (string, error) {
	if o.typ != nil && !types.AssignableTo(o.typ, typ) {
		return "", fmt.Errorf("option %q has type %s, want %s", o.name, o.typ, typ)
	}
	b, ok := typ.Underlying().(*types.Basic)
	if !ok {
		return "", fmt.Errorf("option %q requires a scalar parameter, got %s", o.name, typ)
	}
	v := o.value
	switch {
	case b.Info()&types.IsString != 0 && v.Kind() == constant.String:
		return strconv.Quote(constant.StringVal(v)), nil
	case b.Info()&types.IsBoolean != 0 && v.Kind() == constant.Bool:
		raw := v.ExactString()
		if u.pkg.Scope().Lookup(raw) != nil {
			return "", fmt.Errorf("package shadows boolean literal %s", raw)
		}
		return raw, nil
	case b.Info()&types.IsInteger != 0 && constant.ToInt(v).Kind() == constant.Int:
		n := constant.ToInt(v)
		bits := int(u.sizes.Sizeof(typ)) * 8
		if b.Info()&types.IsUnsigned != 0 {
			if constant.Sign(n) >= 0 && constant.BitLen(n) <= bits {
				return n.ExactString(), nil
			}
		} else if val, ok := constant.Int64Val(n); ok {
			minValue := int64(-1) << (bits - 1)
			if minValue <= val && val <= ^minValue {
				return n.ExactString(), nil
			}
		}
	case b.Info()&types.IsFloat != 0 && (v.Kind() == constant.Float || v.Kind() == constant.Int):
		n, _ := constant.Float64Val(v)
		bits := 64
		if b.Kind() == types.Float32 {
			f, _ := constant.Float32Val(v)
			n, bits = float64(f), 32
		}
		if !math.IsInf(n, 0) {
			return strconv.FormatFloat(n, 'g', -1, bits), nil
		}
	default:
		return "", fmt.Errorf("option %q cannot bind %s to %s", o.name, v, typ)
	}
	return "", fmt.Errorf("option %q overflows %s", o.name, typ)
}

func lazyElem(t types.Type) (types.Type, bool) {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.Obj().Pkg() == nil || n.Obj().Pkg().Path() != RuntimePath || n.Obj().Name() != "Lazy" || n.TypeArgs().Len() != 1 {
		return nil, false
	}
	return n.TypeArgs().At(0), true
}

func (u *unit) bindOption(o option, typ types.Type) (binding, error) {
	for _, arg := range o.typeArgs {
		if err := u.checkEmittedType(arg); err != nil {
			return binding{}, err
		}
	}
	if o.kind == optConst {
		if elem, ok := lazyElem(typ); ok {
			lit, err := u.literal(o, elem)
			if err != nil {
				return binding{}, err
			}
			if err := u.checkEmittedType(elem); err != nil {
				return binding{}, err
			}
			return binding{option: o.name, form: optFormLazyValue, literal: lit, elemType: elem}, nil
		}
		lit, err := u.literal(o, typ)
		if err != nil {
			return binding{}, err
		}
		return binding{option: o.name, form: optFormLiteral, literal: lit}, nil
	}

	withMeta := o.kind == optMetaFunc
	base := binding{
		option:      o.name,
		withMeta:    withMeta,
		optFn:       o.fn,
		optTypeArgs: o.typeArgs,
	}
	if o.fn == nil {
		base.prov = o.prov
	}
	if elem, ok := lazyElem(typ); ok {
		if !types.Identical(o.result, elem) {
			return binding{}, fmt.Errorf("option %q provider returns %s, want %s", o.name, o.result, elem)
		}
		if withMeta {
			if err := u.checkEmittedType(elem); err != nil {
				return binding{}, err
			}
		}
		base.form = optFormLazyCall
		base.elemType = elem
		return base, nil
	}
	if fnSig, ok := typ.Underlying().(*types.Signature); ok {
		if types.AssignableTo(o.typ, typ) {
			base.form = optFormFunc
			return base, nil
		}
		if withMeta && !fnSig.Variadic() &&
			fnSig.Params().Len() == 0 && fnSig.Results().Len() == 1 &&
			types.Identical(o.result, fnSig.Results().At(0).Type()) {
			if err := u.checkEmittedType(o.result); err != nil {
				return binding{}, err
			}
			base.form = optFormMetaClosure
			base.elemType = o.result
			return base, nil
		}
	}
	if types.AssignableTo(o.result, typ) {
		base.form = optFormCall
		return base, nil
	}
	return binding{}, fmt.Errorf("option %q provider returns %s, cannot bind to %s", o.name, o.result, typ)
}

// Passing a provider through unchanged requires no reference to the runtime.
func (b binding) needsRuntime() bool {
	return b.form == optFormLazyValue || b.form == optFormLazyCall || (b.withMeta && b.form != optFormFunc)
}

// Check the complete option set before binding business arguments. A typo
// must not silently fall back to reading a similarly named target parameter.
func (u *unit) optionBindings(target, sig *types.Signature, h *hook, pointIdx int) (map[string]binding, error) {
	if len(h.options) == 0 && h.ann == nil {
		return nil, nil
	}
	out := make(map[string]binding, len(h.options))
	for _, o := range h.options {
		i := -1
		for j := range sig.Params().Len() {
			if sig.Params().At(j).Name() == o.name {
				i = j
				break
			}
		}
		if i < 0 {
			return nil, fmt.Errorf("unknown option %q", o.name)
		}
		typ := sig.Params().At(i).Type()
		if i <= pointIdx || named(typ, "context", "Context") {
			return nil, fmt.Errorf("option %q is reserved", o.name)
		}
		for p := range target.Params().Variables() {
			if p.Name() == o.name {
				return nil, fmt.Errorf("option %q would hide a business parameter", o.name)
			}
		}
		b, err := u.bindOption(o, typ)
		if err != nil {
			return nil, err
		}
		out[o.name] = b
	}
	if h.ann == nil {
		return out, nil
	}
	for p := range sig.Params().Variables() {
		typ := p.Type()
		elem, lazy := lazyElem(typ)
		if lazy {
			typ = elem
		}
		if !types.Identical(typ, h.ann.typ) {
			continue
		}
		name := p.Name()
		if name == "" || name == "_" || input(target, name) >= 0 || out[name].option != "" {
			return nil, fmt.Errorf("annotation would hide parameter %q", name)
		}
		out[name] = binding{option: name, ann: h.ann, lazy: lazy}
	}
	return out, nil
}
