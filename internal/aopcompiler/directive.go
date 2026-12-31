package aopcompiler

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hyperf/hf/internal/aopcomments"
)

func (u *unit) directives(group *ast.CommentGroup, t *target) error {
	for _, c := range group.List {
		kind, tail := aopcomments.Split(c.Text)
		if kind != "annotation" {
			continue
		}
		if t == nil || t.decl.Body == nil {
			return u.errorf(c.Pos(), "//hyperf:annotation must precede a function or method body")
		}
		name, args := directiveWord(tail)
		typ, err := u.directiveType(t.file, name)
		if err != nil {
			return u.errorf(c.Pos(), "//hyperf:annotation: %v", err)
		}
		fields, err := u.directiveFields(typ, args)
		if err != nil {
			return u.errorf(c.Pos(), "//hyperf:annotation %s: %v", name, err)
		}
		t.annotations = append(t.annotations, &annotation{typ: typ, pos: c.Pos(), fields: fields, directive: true})
	}
	return nil
}

func directiveWord(text string) (string, string) {
	if i := strings.IndexFunc(text, unicode.IsSpace); i >= 0 {
		return text[:i], strings.TrimSpace(text[i:])
	}
	return text, ""
}

func (u *unit) directiveType(file *source, name string) (types.Type, error) {
	pkg, member := u.pkg, name
	if qualifier, field, qualified := strings.Cut(name, "."); qualified {
		pkg, member = nil, field
		for _, spec := range file.syntax.Imports {
			imp := u.info.PkgNameOf(spec)
			if imp == nil {
				continue
			}
			local := imp.Name()
			if local == "_" {
				local = imp.Imported().Name()
			}
			if local != qualifier {
				continue
			}
			if pkg != nil && pkg != imp.Imported() {
				return nil, fmt.Errorf("ambiguous import %q; use an explicit alias with aop.WithAnnotation", qualifier)
			}
			pkg = imp.Imported()
		}
		if pkg == nil {
			return nil, fmt.Errorf("import %q in this file (a blank import is sufficient)", qualifier)
		}
		if !token.IsExported(member) {
			return nil, fmt.Errorf("%q must be exported", name)
		}
	}
	obj, ok := pkg.Scope().Lookup(member).(*types.TypeName)
	if !ok || !annotationType(obj.Type()) {
		return nil, fmt.Errorf("expected a named struct that does not implement aop.Aspect, got %q", name)
	}
	if generic, ok := obj.Type().(interface{ TypeParams() *types.TypeParamList }); ok && generic.TypeParams().Len() != 0 {
		return nil, fmt.Errorf("%q needs type arguments; use aop.WithAnnotation", name)
	}
	return obj.Type(), nil
}

// Only direct fields participate, even on toolchains that allow promoted
// fields in composite literals. Go checks duplicates and representability.
func (u *unit) directiveFields(typ types.Type, args string) (string, error) {
	if args == "" {
		return "", nil
	}
	fset := token.NewFileSet()
	srcFile := fset.AddFile("", fset.Base(), len(args))
	var lexErr string
	var s scanner.Scanner
	s.Init(srcFile, []byte(args), func(_ token.Position, msg string) {
		if lexErr == "" {
			lexErr = msg
		}
	}, scanner.ScanComments)
	var fields []string
	for {
		pos, tok, key := s.Scan()
		if tok == token.SEMICOLON && key == "\n" {
			pos, tok, key = s.Scan()
		}
		if tok == token.EOF {
			break
		}
		_, eq, _ := s.Scan()
		if tok != token.IDENT || !token.IsExported(key) || eq != token.ASSIGN {
			return "", fmt.Errorf("expected exported Field=literal, got %q", key)
		}
		if _, path, _ := types.LookupFieldOrMethod(typ, false, u.pkg, key); len(path) != 1 {
			return "", fmt.Errorf("expected a direct field %s on %s", key, typ)
		}
		var sign string
		pos, tok, value := s.Scan()
		if tok == token.ADD || tok == token.SUB {
			sign = tok.String()
			pos, tok, value = s.Scan()
		}
		switch {
		case tok == token.INT || tok == token.FLOAT:
		case sign == "" && (tok == token.CHAR || tok == token.STRING):
		case sign == "" && tok == token.IDENT && (value == "true" || value == "false"):
			if err := u.checkPredeclared(value); err != nil {
				return "", err
			}
		default:
			if lexErr != "" {
				return "", fmt.Errorf("invalid literal for %s: %s", key, lexErr)
			}
			return "", fmt.Errorf("expected a Go literal for %s", key)
		}
		if lexErr != "" {
			return "", fmt.Errorf("invalid literal for %s: %s", key, lexErr)
		}
		end := srcFile.Offset(pos) + len(value)
		if end < len(args) {
			r, _ := utf8.DecodeRuneInString(args[end:])
			if !unicode.IsSpace(r) {
				return "", fmt.Errorf("expected whitespace after %s literal", key)
			}
		}
		fields = append(fields, key+": "+sign+value)
	}
	body := strings.Join(fields, ", ")
	// Bind the actual type in a private scope, including for blank imports.
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "", "package check; var _ = A{"+body+"}", parser.SkipObjectResolution)
	if err != nil {
		return "", err
	}
	pkg := types.NewPackage("check", "check")
	pkg.Scope().Insert(types.NewTypeName(token.NoPos, pkg, "A", typ))
	conf := types.Config{Sizes: u.sizes}
	if err := types.NewChecker(&conf, fs, pkg, nil).Files([]*ast.File{f}); err != nil {
		if e, ok := err.(types.Error); ok {
			return "", errors.New(e.Msg)
		}
		return "", err
	}
	return body, nil
}
