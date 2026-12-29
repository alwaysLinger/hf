package compiler

import (
	"go/constant"
	"go/token"
	"go/types"
	"testing"
)

func TestComponentVersions(t *testing.T) {
	info := ComponentInfo{Min: "v0.1.0-beta.1", Before: "v0.2.0"}
	for version, valid := range map[string]bool{
		"v0.1.0-beta.1": true, "v0.1.0": true, "v0.1.2": true, "v0.1.0-alpha.2": false,
		"v0.2.0": false, "v0.3.0": false, "": false,
	} {
		info.Framework = version
		if (info.checkVersion() == nil) != valid {
			t.Fatal(version)
		}
	}
	for _, v := range []ComponentInfo{
		{Min: "latest"}, {Before: "v1"}, {Min: "v1.0.0", Before: "v1.0.0"},
	} {
		v.Framework = "v0.1.0"
		if v.checkVersion() == nil {
			t.Fatal(v)
		}
	}
	if err := (ComponentInfo{}).checkVersion(); err != nil {
		t.Fatal(err)
	}
	mod := &moduleInfo{Path: "example.org/a", Version: "v1.0.0", Replace: &moduleInfo{Path: "../local"}}
	if mod.version() != "" {
		t.Fatal("unverified replacement")
	}
}

func TestComponentMetadata(t *testing.T) {
	pkg := types.NewPackage("example.org/sample", "sample")
	add := func(key, value string) {
		pkg.Scope().Insert(types.NewConst(token.NoPos, pkg, key, types.Typ[types.UntypedString], constant.MakeString(value)))
	}
	add("HFMinVersion", "v1.0.0")
	add("HFConfigTemplate", `{"limit":1}`)
	info, err := describeComponent(pkg, "v1.0.0", "v1.0.0", "services.sample")
	if err != nil || info.Mount != "services.sample" || info.Template == "" {
		t.Fatal(info, err)
	}
	if _, err := describeComponent(pkg, "v1.0.0", "v1.0.0", ""); err == nil {
		t.Fatal("missing config path")
	}
	pkg.Scope().Insert(types.NewVar(token.NoPos, pkg, "HFBeforeVersion", types.Typ[types.String]))
	if _, err := describeComponent(pkg, "v1.0.0", "v1.0.0", "services.sample"); err == nil {
		t.Fatal("runtime metadata accepted")
	}
}
