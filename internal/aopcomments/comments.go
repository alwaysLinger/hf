// Package aopcomments recognizes generated documentation, never string literals.
package aopcomments

import (
	"fmt"
	"go/ast"
)

const Begin = "//hyperf:aop:generated:begin"
const End = "//hyperf:aop:generated:end"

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
