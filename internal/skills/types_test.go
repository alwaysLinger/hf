package skills

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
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
	delete(b.Files, "hf-missing/references/a.md")
	for _, path := range []string{"examples/app.go", "references/demo/main.md", "references/main.go"} {
		if ValidPath("hf-demo/" + path) {
			t.Errorf("unexpected example path %q", path)
		}
	}
	const example = "hf-demo/references/example.md"
	b.Files[example] = []byte("```go\npackage main\n```\n")
	if err := ValidateBundle(b); err != nil {
		t.Fatal("Markdown example rejected", err)
	}
	for i := len(b.Files); i < MaxFiles; i++ {
		b.Files[fmt.Sprintf("hf-demo/references/t%d.md", i)] = body
	}
	if err := ValidateBundle(b); err != nil {
		t.Fatal("file count at limit", err)
	}
	b.Files["hf-demo/references/extra.md"] = body
	if err := ValidateBundle(b); err == nil {
		t.Fatal("accepted too many files")
	}
	b.Files = map[string][]byte{good: body}
	page := bytes.Repeat([]byte{'x'}, MaxFile)
	for i, remaining := 0, MaxBytes-len(body); remaining > 0; i, remaining = i+1, remaining-MaxFile {
		b.Files[fmt.Sprintf("hf-demo/references/p%d.md", i)] = page[:min(remaining, MaxFile)]
	}
	if err := ValidateBundle(b); err != nil {
		t.Fatal("total size at limit", err)
	}
	b.Files[example] = []byte{'x'}
	if err := ValidateBundle(b); err == nil {
		t.Fatal("accepted bundle one byte over limit")
	}
}

func TestCatalogIdentity(t *testing.T) {
	b, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(Names(b.Files), []string{"hf-assistant"}) || len(b.Files) != 1+48+5 {
		t.Fatal("expected a single entry, 48 topics and 5 examples")
	}
	for _, topic := range []string{"project", "http", "database", "queue", "testing"} {
		if len(b.Files["hf-assistant/references/example-"+topic+".md"]) == 0 {
			t.Errorf("missing Markdown example for %s", topic)
		}
	}
	d := Digest(b)
	data, err := os.ReadFile("testdata/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Version != b.Version || manifest.Digest != d || ManifestDigest(manifest.Version, manifest.Files) != d {
		for path, body := range b.Files {
			if manifest.Files[path] != storeHash(body) {
				t.Errorf("missing or changed in embedded catalog: %s", path)
			}
		}
		for path := range manifest.Files {
			if _, ok := b.Files[path]; !ok {
				t.Errorf("missing from embedded catalog: %s", path)
			}
		}
		t.Fatalf("embedded %s %s differs from manifest %s %s", b.Version, d, manifest.Version, manifest.Digest)
	}
	b.Files["hf-assistant/SKILL.md"][0]++
	again, err := Builtin()
	if err != nil || d == Digest(b) || d != Digest(again) {
		t.Fatal("content drift or mutable catalog", err)
	}
}
