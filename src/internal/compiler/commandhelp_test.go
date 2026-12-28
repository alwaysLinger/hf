package compiler

import (
	"fmt"
	"go/ast"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCommandHelp(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	root := t.TempDir()
	framework, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	write := func(file, body string) {
		t.Helper()
		path := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", fmt.Sprintf(`module example.org/help

go 1.26.0

require github.com/hyperf/hf v0.0.0
replace github.com/hyperf/hf => %q
`, framework))
	write("plugin/plugin.go", `package plugin
import "context"
func ConfigProvider() map[string]any { return nil }

//hyperf:command app:info
//hf:summary 显示应用信息
func Info(context.Context, []string) (string, error) { return "", nil }
`)
	write("plain/plain.go", `package plain
import "context"
//hyperf:command hidden
func Hidden(context.Context, []string) (string, error) { return "", nil }
`)
	const file = "modules/app/app.go"
	const body = `package app
import "context"
import _ "example.org/help/plain"
//hyperf:component
import _ "example.org/help/plugin"

// Ping should never appear in the command description.
// hf:summary not a directive
//hyperf:command ping
func Ping(context.Context, []string) (string, error) { return "", nil }

//hf:usage order [NAME]
//hyperf:command order
//hf:summary 创建订单
//hf:example order "two  words"
func Order(context.Context, []string) (string, error) { return "", nil }
`
	write(file, body)
	p, err := Generate(root, false)
	if err != nil {
		t.Fatal(err)
	}
	want := []CommandHelp{
		{Name: "app:info", Summary: "显示应用信息"},
		{Name: "order", Summary: "创建订单", Usage: "order [NAME]", Example: `order "two  words"`},
		{Name: "ping"},
	}
	if got := p.CommandHelp(); !slices.Equal(got, want) {
		t.Fatalf("command help = %+v, want %+v", got, want)
	}

	// Changing just the help text must not make the assembly or manifest stale.
	write(file, strings.Replace(body, "创建订单", "提交订单", 1))
	p, err = Generate(root, true)
	if err != nil {
		t.Fatal(err)
	}
	want[1].Summary = "提交订单"
	if got := p.CommandHelp(); !slices.Equal(got, want) {
		t.Fatalf("updated help = %+v, want %+v", got, want)
	}

	for _, misplaced := range []string{"//hf:usage ping\n", "//hf:summary ignored\nfunc Other() {}\n"} {
		write(file, body+misplaced)
		_, err := scan(root)
		if err == nil || !strings.Contains(err.Error(), file+":") || !strings.Contains(err.Error(), "unattached") {
			t.Fatalf("expected source location for %q, got %v", misplaced, err)
		}
	}
}

func TestInvalidCommandHelp(t *testing.T) {
	if _, err := readCommandHelp("ping\x1b[0m", &ast.CommentGroup{}, nil); err == nil {
		t.Fatal("accepted terminal control character in command name")
	}
	for _, tc := range []struct {
		line string
		want string
	}{
		{"//hf:summary  ", "empty"},
		{"//hf:usage", "empty"},
		{"//hf:example", "empty"},
		{"//hf:summary a\n//hf:summary b", "duplicate"},
		{"//hf:usage ping\n//hf:usage ping [N]", "duplicate"},
		{"//hf:example ping\n//hf:example ping", "duplicate"},
		{"//hf:usage app ping", "ping"},
		{"//hf:example ping-pong 1", "ping"},
		{"//hf:summary a\x1b[0m", "control"},
		{"//hf:example ping\t5", "control"},
		{"//hf:usage ping\u2028other", "control"},
		{"//hf:summary a\u202eb", "control"},
	} {
		doc := &ast.CommentGroup{}
		for _, line := range strings.Split(tc.line, "\n") {
			doc.List = append(doc.List, &ast.Comment{Text: line})
		}
		_, err := readCommandHelp("ping", doc, map[*ast.Comment]bool{})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: expected %q, got %v", tc.line, tc.want, err)
		}
	}
}
