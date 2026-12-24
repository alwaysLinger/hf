// Package rpn evaluates decimal postfix expressions with truncation after each operation.
package rpn

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

var (
	ErrExpression = errors.New("rpn: invalid expression")
	ErrBinding    = errors.New("rpn: binding not found")
	ErrDivision   = errors.New("rpn: division by zero")
	ErrLimit      = errors.New("rpn: limit exceeded")
	decimal       = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)$`)
	binding       = regexp.MustCompile(`^\[([0-9]+)\]$`)
)

// Calculate accepts decimal literals, [0] style bindings (key "0"), and + - * /.
// Scale is 0..64. Size limits apply to expressions, inputs and intermediate results.
func Calculate(expr string, bindings map[string]string, scale int) (string, error) {
	if scale < 0 || scale > 64 || len(expr) > 16384 {
		return "", ErrLimit
	}
	tokens := strings.Fields(expr)
	if len(tokens) > 1024 {
		return "", ErrLimit
	}
	unit := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale)), nil)
	stack := make([]*big.Rat, 0, len(tokens))
	for i, token := range tokens {
		if token != "+" && token != "-" && token != "*" && token != "/" {
			if match := binding.FindStringSubmatch(token); match != nil {
				value, ok := bindings[match[1]]
				if !ok {
					return "", fmt.Errorf("%w: %s", ErrBinding, token)
				}
				token = value
			}
			if len(token) > 256 {
				return "", ErrLimit
			}
			if !decimal.MatchString(token) {
				return "", fmt.Errorf("%w at token %d", ErrExpression, i)
			}
			number, ok := new(big.Rat).SetString(token)
			if !ok {
				return "", ErrExpression
			}
			stack = append(stack, number)
			continue
		}
		n := len(stack)
		if n < 2 {
			return "", fmt.Errorf("%w at operator %d", ErrExpression, i)
		}
		a, b := stack[n-2], stack[n-1]
		switch token {
		case "+":
			a.Add(a, b)
		case "-":
			a.Sub(a, b)
		case "*":
			a.Mul(a, b)
		case "/":
			if b.Sign() == 0 {
				return "", ErrDivision
			}
			a.Quo(a, b)
		}
		truncate(a, unit)
		if a.Num().BitLen() > 4096 {
			return "", ErrLimit
		}
		stack = stack[:n-1]
	}
	if len(stack) != 1 {
		return "", ErrExpression
	}
	if len(tokens) == 1 {
		truncate(stack[0], unit)
	}
	return stack[0].FloatString(scale), nil
}

func truncate(x *big.Rat, unit *big.Int) {
	n := new(big.Int).Mul(x.Num(), unit)
	n.Quo(n, x.Denom())
	x.SetFrac(n, unit)
}
