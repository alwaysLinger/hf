package rpn

import (
	"errors"
	"strings"
	"testing"
)

func TestDecimalScaleAndBindings(t *testing.T) {
	for expr, want := range map[string]string{
		"[0] 3 / 3 *":               "-0.99",
		"9007199254740993.01 .02 +": "9007199254740993.03",
		"1.005 1.005 +":             "2.01",
		"2 3 -":                     "-1.00", "-0.009": "0.00", "7 2 /": "3.50",
	} {
		got, err := Calculate(expr, map[string]string{"0": "-1"}, 2)
		if err != nil || got != want {
			t.Fatalf("%s = %q %v", expr, got, err)
		}
	}
}

func TestRejectInvalid(t *testing.T) {
	for expr, want := range map[string]error{
		"": ErrExpression, "1 +": ErrExpression, "1 2": ErrExpression, "1e2": ErrExpression,
		"[2] 2 +": ErrBinding, "1 0 /": ErrDivision, strings.Repeat("2", 257): ErrLimit,
	} {
		if _, err := Calculate(expr, nil, 2); !errors.Is(err, want) {
			t.Fatalf("%q: %v", expr, err)
		}
	}
	if _, err := Calculate("2", nil, -1); !errors.Is(err, ErrLimit) {
		t.Fatal(err)
	}
}
