package scaffold

import (
	"bytes"
	"strings"
	"testing"
)

const basic = "crud create\ncrud get\ncrud update\ncrud delete\n"

func TestInvalidDeclarations(t *testing.T) {
	cases := []struct{ input, diagnostic string }{
		{"", ":1: missing CRUD"},
		{"crud get\ncrud update\ncrud delete\n", ":4: missing CRUD at end of file: create"},
		{"crud create\ncrud update\ncrud delete\n", ":4: missing CRUD at end of file: get"},
		{"crud create\ncrud get\ncrud delete\n", ":4: missing CRUD at end of file: update"},
		{"crud create\ncrud get\ncrud update\n", ":4: missing CRUD at end of file: delete"},
		{basic + "crud get", ":5: duplicate"},
		{basic + "crud read", ":5: unknown CRUD"},
		{basic + "action get Get", ":5: reserved action"},
		{basic + "action poll Poll\naction poll Other", ":6: duplicate"},
		{basic + "action poll", ":5: expected"},
		{basic + "action poll Poll extra", ":5: expected"},
		{basic + "GET poll Poll", ":5: expected"},
		{basic + "action Poll Poll", ":5: invalid action"},
		{basic + "action 1poll Poll", ":5: invalid action"},
		{basic + "action poll/1 Poll", ":5: invalid action"},
		{basic + "action " + strings.Repeat("a", 33) + " Poll", ":5: invalid action"},
		{basic + "action poll func", ":5: invalid Go"},
		{basic + "action poll _", ":5: invalid Go"},
		{basic + "action poll f()", ":5: invalid Go"},
		{basic + "action poll domain.F", ":5: invalid Go"},
		{basic + "action poll init", ":5: invalid Go"},
	}
	for _, tc := range cases {
		if _, err := render([]byte(tc.input)); err == nil || !strings.Contains(err.Error(), source+tc.diagnostic) {
			t.Errorf("%q: want %q, got %v", tc.input, tc.diagnostic, err)
		}
	}
}

func TestValidDeclarations(t *testing.T) {
	decl := basic + "\n action a_2\tPoll\r\naction " + strings.Repeat("z", 32) + " another"
	got, err := render([]byte(decl))
	if err != nil {
		t.Fatal(err)
	}
	for _, snippet := range []string{header, `[]string{"create", "get", "update", "delete"}`, `{Name: "a_2", Rule: Poll}`, "Rule: another"} {
		if !bytes.Contains(got, []byte(snippet)) {
			t.Errorf("missing %q in %s", snippet, got)
		}
	}
}
