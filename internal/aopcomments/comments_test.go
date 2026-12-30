package aopcomments

import "testing"

func TestHasDirective(t *testing.T) {
	for _, tc := range []struct {
		source string
		active bool
	}{
		{"//hyperf:before log", true},
		{"//hyperf: \t aspect log", true},
		{"//hyperf:beforehand log", false},
		{`const Hint = "//hyperf:before log"`, false},
		{"/* //hyperf:before log */", false},
		{Begin + "\n//hyperf:before log\n" + End, false},
	} {
		if HasDirective([]byte("package demo\n"+tc.source+"\n"), "before", "aspect") != tc.active {
			t.Errorf("misclassified %q", tc.source)
		}
	}
}
