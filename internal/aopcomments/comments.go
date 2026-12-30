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
)

const Begin = "//hyperf:aop:generated:begin"
const End = "//hyperf:aop:generated:end"

const Prefix = "//hyperf:"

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
			fields := Fields(comment.Text)
			if len(fields) > 0 && slices.Contains(kinds, fields[0]) {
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
