package stringable

import (
	"math"
	"testing"
)

func TestUnicode(t *testing.T) {
	v := Value(" 中文-🐈-cli ")
	s := v.Trim()
	if s.Length() != 8 || s.Before("-") != "中文" || s.After("-") != "🐈-cli" || s.Substr(3, 1) != "🐈" || s.Substr(-3, math.MaxInt) != "cli" || s.Substr(1, -4) != "文-🐈" {
		t.Fatal(s)
	}
	if v != " 中文-🐈-cli " || s.Before("") != s || s.After("missing") != s || s.Contains("") || s.Replace("", "x") != s || s.Substr(math.MaxInt, 2) != "" {
		t.Fatal("boundary")
	}
	if s.Append("-", "end").Replace("-", "_").Upper() != "中文_🐈_CLI_END" || Value("  order_line-item ").Camel() != "orderLineItem" {
		t.Fatal("chain")
	}
}
