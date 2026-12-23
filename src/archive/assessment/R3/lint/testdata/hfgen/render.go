package main

import (
	"bytes"
	"fmt"
	"go/format"
	"slices"
	"strings"
)

func generate(opt options) ([]byte, error) {
	s, err := readSource(opt)
	if err != nil {
		return nil, err
	}
	ops, err := s.operations()
	if err != nil {
		return nil, err
	}
	steps, err := s.plan(opt, ops)
	if err != nil {
		return nil, err
	}
	root := steps[len(steps)-1].p
	if err = s.bindHooks(root, ops); err != nil {
		return nil, err
	}
	if err = s.guard(root, ops, opt.strict); err != nil {
		return nil, err
	}
	return render(opt, s.files[0].Name.Name, steps, ops)
}

func render(o options, pkg string, steps []step, ops []operation) ([]byte, error) {
	var b bytes.Buffer
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("%s", banner)
	if o.exclude != "" {
		line("// Excluded from analysis: %s", o.exclude)
	}
	line("package %s\n", pkg)
	if slices.ContainsFunc(ops, func(m operation) bool {
		return slices.Contains(m.inputs, "context.Context") || slices.Contains(m.outputs, "context.Context")
	}) {
		line("import \"context\"\n")
	}
	wrapper := "hf" + o.target
	line("// %s builds a new graph. Each binding is reused within this call.", o.factory)
	line("func %s(st %s) %s {", o.factory, o.input, o.target)
	vars := map[string]string{o.input: "st"}
	for i, st := range steps {
		name := fmt.Sprintf("dep%d", i)
		if st.key == o.target {
			name = "raw"
		}
		vars[st.key] = name
		var args []string
		for _, need := range st.p.needs {
			args = append(args, vars[need])
		}
		if len(st.alternatives) > 0 {
			line("// %s wins at priority %d.", st.p.fn.Name, st.p.priority)
			for _, alt := range st.alternatives {
				line("// Skipped %s at priority %d.", alt.fn.Name, alt.priority)
			}
		}
		line("var %s %s = %s(%s)", name, st.key, st.p.fn.Name, strings.Join(args, ", "))
	}
	line("return %s{next: raw}\n}\n", wrapper)
	line("type %s struct { next %s }", wrapper, o.target)
	line("var _ %s = %s{}\n", o.target, wrapper)
	for _, op := range ops {
		var params, args, order []string
		for i, t := range op.inputs {
			a := fmt.Sprintf("arg%d", i)
			if i == 0 && t == "context.Context" {
				a = "ctx"
			}
			if i == 1 {
				a = "in"
			}
			args = append(args, a)
			params = append(params, a+" "+t)
		}
		signature := "(" + strings.Join(params, ", ") + ")"
		switch len(op.outputs) {
		case 0:
		case 1:
			signature += " " + op.outputs[0]
		default:
			signature += " (" + strings.Join(op.outputs, ", ") + ")"
		}
		ret := ""
		if len(op.outputs) > 0 {
			ret = "return "
		}
		for _, h := range op.hooks {
			order = append(order, fmt.Sprintf("%s(%d)", h.name, h.priority))
		}
		order = append(order, "next."+op.name)
		line("// %s: %s", op.name, strings.Join(order, " -> "))
		line("func (w %s) %s%s {", wrapper, op.name, signature)
		next := "w.next." + op.name
		expr := next + "(" + strings.Join(args, ", ") + ")"
		for i := len(op.hooks) - 1; i >= 0; i-- {
			expr = op.hooks[i].name + "(" + strings.Join(append(args, next), ", ") + ")"
			if i > 0 {
				next = "func" + signature + " { " + ret + expr + " }"
			}
		}
		line("%s%s\n}\n", ret, expr)
	}
	return format.Source(b.Bytes())
}
