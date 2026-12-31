// Package aopcomments recognizes generated documentation, never string literals.
package aopcomments

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"unicode"
)

const Begin = "//hyperf:aop:generated:begin"
const End = "//hyperf:aop:generated:end"

const Prefix = "//hyperf:"

// Split separates an HF directive from its arguments without changing
// whitespace inside quoted values. A space after the colon is optional.
func Split(comment string) (kind, args string) {
	text, ok := strings.CutPrefix(comment, Prefix)
	if !ok {
		return "", ""
	}
	text = strings.TrimSpace(text)
	if i := strings.IndexFunc(text, unicode.IsSpace); i >= 0 {
		return text[:i], strings.TrimSpace(text[i:])
	}
	return text, ""
}

// Fields recognizes an HF line comment, including whitespace after the colon.
func Fields(comment string) []string {
	text, ok := strings.CutPrefix(comment, Prefix)
	if !ok {
		return nil
	}
	return strings.Fields(text)
}

// HasDirective is a prefilter. Only the full declaration pass diagnoses
// syntax errors, malformed snapshots and invalid attachment sites.
func HasDirective(data []byte, kinds ...string) bool {
	if !bytes.Contains(data, []byte(Prefix)) {
		return false
	}
	file, _ := parser.ParseFile(token.NewFileSet(), "", data, parser.ParseComments|parser.SkipObjectResolution)
	if file == nil {
		return false
	}
	ignored, err := Filter(file)
	if err != nil {
		// The declaration pass must report a malformed snapshot even
		// when this package contains no other AOP declarations.
		return true
	}
	for _, group := range file.Comments {
		if ignored[group.List[0]] {
			continue
		}
		for _, comment := range group.List {
			kind, _ := Split(comment.Text)
			if kind != "" && slices.Contains(kinds, kind) {
				return true
			}
		}
	}
	return false
}

// Filter identifies only complete, contiguous comment blocks from scanner input.
func Filter(f *ast.File) (map[*ast.Comment]bool, error) {
	blocks := map[*ast.Comment]bool{}
	for _, g := range f.Comments {
		if g.List[0].Text == Begin && g.List[len(g.List)-1].Text == End {
			for _, c := range g.List[1 : len(g.List)-1] {
				if c.Text == Begin || c.Text == End {
					return nil, fmt.Errorf("nested AOP snapshot")
				}
			}
			for _, c := range g.List {
				blocks[c] = true
			}
			continue
		}
		for _, c := range g.List {
			if c.Text == Begin || c.Text == End {
				return nil, fmt.Errorf("malformed AOP snapshot")
			}
		}
	}
	return blocks, nil
}

// Scan skips snapshots and rejects obsolete directives, including detached
// ones. Cleaning old snapshots only needs Filter and stays usable during migration.
func Scan(fs *token.FileSet, f *ast.File) (map[*ast.Comment]bool, error) {
	ignored, err := Filter(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fs.Position(f.Pos()), err)
	}
	for _, group := range f.Comments {
		for _, c := range group.List {
			if ignored[c] {
				continue
			}
			kind, _ := Split(c.Text)
			switch kind {
			case "before", "after", "aspect", "repeat":
				return nil, fmt.Errorf("%s: %s was removed; use aop.Weave or //hyperf:annotation", fs.Position(c.Pos()), Prefix+kind)
			}
		}
	}
	return ignored, nil
}
