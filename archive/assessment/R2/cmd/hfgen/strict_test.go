package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestStrictRejectsKnownBoundary(t *testing.T) {
	opt := configFor(filepath.Join("testdata", "indirect"))
	if _, err := generate(opt); err != nil {
		t.Fatalf("default mode must preserve the runtime witness: %v", err)
	}
	opt.strict = true
	_, err := generate(opt)
	if err == nil || !strings.Contains(err.Error(), "dispatch.go:") || !strings.Contains(err.Error(), "strict: raw receiver c used as a value in Retry") {
		t.Fatalf("missing dispatch diagnostic: %v", err)
	}
	t.Log(err)
}

func TestStrictRejectsValueUses(t *testing.T) {
	cases := []struct{ name, decl string }{
		{"return", "func (c *Core) Expose()Service{return c}"},
		{"closure", "func (c *Core) Deferred()func()Service{return func()Service{return c}}"},
		{"value_receiver", "func (v Core) Copy() any{return v}"},
		{"argument", "func (c *Core) Dispatch(){handle((c))};func handle(Service){}"},
		{"local_alias_conservative", "func(c *Core) Temp(){alias:=c;_=alias}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opt := example(t, sample+tc.decl)
			if _, err := generate(opt); err != nil {
				t.Fatalf("default mode changed: %v", err)
			}
			opt.strict = true
			if _, err := generate(opt); err == nil || !strings.Contains(err.Error(), "strict: raw receiver") {
				t.Fatal(err)
			}
		})
	}
}

func TestStrictPreservesSafeGraph(t *testing.T) {
	src := strings.Replace(sample, "type Core struct{}", "type Core struct{field int}", 1) + `
func(c *Core) local()int{return c.field}
func(c *Core) Read()int{
    if (c).field==0{c.field=c.local()}
    add:=func(c int)int{return c+1}
    return add(c.field)
}
`
	opt := example(t, src)
	normal, err := generate(opt)
	if err != nil {
		t.Fatal(err)
	}
	opt.strict = true
	strict, err := generate(opt)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(normal, strict) {
		t.Fatal("strict mode changed emitted source")
	}
}

func TestStrictLeadReadOnly(t *testing.T) {
	opt := configFor(filepath.Join("..", "..", "lead"))
	opt.exclude = "manual.go"
	opt.strict = true
	if err := run(opt, true); err != nil {
		t.Fatal(err)
	}
}

// A trusted constructor can put the raw value behind another interface.
// Keep the limitation measurable. This fixture is a static check only.
func TestStrictKnownFieldBoundary(t *testing.T) {
	src := strings.Replace(sample, "type Core struct{}", "type Core struct{self Service}", 1)
	src = strings.Replace(src, "return &Core{}", "v:=&Core{}; v.self=v; return v", 1) + `
func (c *Core) Retry(n int)int{return c.self.Submit(n)}
`
	opt := example(t, src)
	opt.strict = true
	if _, err := generate(opt); err != nil {
		t.Fatalf("field limitation changed: %v", err)
	}
	t.Log("known static miss: trusted constructor stored raw implementation in interface field")
}
