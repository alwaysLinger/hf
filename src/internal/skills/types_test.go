package skills

import (
	"bytes"
	"testing"
)

func TestBundleBoundary(t *testing.T) {
	good := "hf-demo/SKILL.md"
	body := []byte("---\nname: hf-demo\ndescription: test demo\n---\n\n# Demo\n")
	b := Bundle{"1.2.3", map[string][]byte{good: body}}
	if err := ValidateBundle(b); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hf-demo", "../hf-demo/SKILL.md", "hf-demo/../../outside", "hf-demo/references/prn.md", "hf-a/REFERENCES/a.md", "hf-foo/skill.md", "hf-test/a.md", "hf-demo/references/../SKILL.md", "hf-test/references/main.sh", "hf-demo//SKILL.md", "hf-a\\SKILL.md", "hf--foo/SKILL.md"} {
		if ValidPath(name) {
			t.Errorf("accepted %q", name)
		}
	}
	for _, v := range []string{"v1.0.0", "1", "0.1", "01.0.0", "1.2.3-beta", "1.2.3+build", "1.2.3/other"} {
		if ValidVersion(v) {
			t.Errorf("accepted version %q", v)
		}
	}
	for _, p := range [][]byte{nil, []byte("no name"), bytes.Replace(body, []byte("hf-demo"), []byte("hf-foo"), 1), bytes.Repeat(body, MaxFile)} {
		if err := ValidateBundle(Bundle{b.Version, map[string][]byte{good: p}}); err == nil {
			t.Fatal("accepted broken skill")
		}
	}
	b.Files["hf-missing/references/a.md"] = body
	if err := ValidateBundle(b); err == nil {
		t.Fatal("accepted orphan reference")
	}
}

func TestCatalogIdentity(t *testing.T) {
	b, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Files) != 96 || len(Names(b.Files)) != 48 {
		t.Fatal("expected 48 skills and their checks")
	}
	d := Digest(b)
	b.Files["hf-project/SKILL.md"][0]++
	again, err := Builtin()
	if err != nil || d == Digest(b) || d != Digest(again) {
		t.Fatal("content drift or mutable catalog", err)
	}
}
