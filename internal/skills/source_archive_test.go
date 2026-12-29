package skills

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

func TestSourceArchive(t *testing.T) {
	const version = "1.2.3"
	b := sourceBundle(version)
	raw, err := BuildArchive(b)
	if err != nil {
		t.Fatal(err)
	}
	again, err := BuildArchive(b)
	if err != nil || !bytes.Equal(raw, again) {
		t.Fatal("archive not reproducible", err)
	}
	b.Files["hf-demo/../README.md"] = []byte("invalid")
	if _, err := BuildArchive(b); err == nil {
		t.Fatal("packed unsafe name")
	}
}

func TestSourceRejectsUnsafeSignedArchives(t *testing.T) {
	const version = "1.2.3"
	s, key := sourceFixture(t)
	type entry struct {
		name  string
		data  []byte
		mode  os.FileMode
		extra []byte
	}
	const doc = "hf-demo/SKILL.md"
	main := entry{name: doc, data: sourceBundle(version).Files[doc]}
	ref := entry{name: "hf-demo/references/extra.md", data: []byte("demo")}
	write := func(entries []entry, change func([]byte) []byte) []byte {
		t.Helper()
		var raw bytes.Buffer
		z := zip.NewWriter(&raw)
		files := map[string]string{}
		add := func(item entry) {
			t.Helper()
			h := &zip.FileHeader{Name: item.name, Method: zip.Deflate, Extra: item.extra}
			h.SetMode(item.mode)
			w, err := z.CreateHeader(h)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write(item.data); err != nil {
				t.Fatal(err)
			}
		}
		for _, item := range entries {
			add(item)
			files[item.name] = fmt.Sprintf("%x", sha256.Sum256(item.data))
		}
		manifest, _ := json.Marshal(map[string]any{"version": version, "files": files})
		if change != nil {
			manifest = change(manifest)
		}
		if manifest != nil {
			add(entry{name: "manifest.json", data: manifest})
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return raw.Bytes()
	}
	// Re-sign each fixture to exercise the ZIP and manifest boundaries themselves.
	open := func(raw []byte) error {
		t.Helper()
		index := signedForTest(t, key, sourceIndex(s, sourceRelease(version, raw)))
		data, err := Offline(index, version, raw)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = s.Open(data, "", Floor{})
		return err
	}
	base := write([]entry{main}, nil)
	if err := open(base); err != nil {
		t.Fatal("invalid positive control", err)
	}
	for _, name := range []string{
		"../escape", "/hf-demo/SKILL.md", "hf-demo/../hf-demo/SKILL.md", "./hf-demo/SKILL.md",
		"hf-demo//SKILL.md", "hf-demo\\SKILL.md", "C:/hf-demo/SKILL.md", "hf-demo/skill.md",
		"hf-demo/run.sh", "hf-demo/references/con.md", "hf-demo/references/../extra.md", doc,
	} {
		t.Run(name, func(t *testing.T) {
			if err := open(write([]entry{main, {name: name, data: main.data}}, nil)); err == nil {
				t.Fatal("accepted unsafe path")
			}
		})
	}
	for _, mode := range []os.FileMode{0755, os.ModeSymlink | 0644, os.ModeNamedPipe | 0644, os.ModeDevice | 0644, os.ModeSetuid | 0644} {
		item := ref
		item.mode = mode
		if err := open(write([]entry{main, item}, nil)); err == nil {
			t.Errorf("accepted file mode %v", mode)
		}
	}
	link := ref
	link.extra = []byte{0x0d, 0, 0, 0}
	if err := open(write([]entry{main, link}, nil)); err == nil {
		t.Error("accepted Unix link metadata")
	}
	oversize := ref
	oversize.data = bytes.Repeat([]byte{'x'}, MaxFile+1)
	if err := open(write([]entry{main, oversize}, nil)); err == nil {
		t.Error("accepted oversize file")
	}
	for _, count := range []int{MaxFiles, MaxBytes / MaxFile} {
		entries := []entry{main}
		content := []byte("x")
		if count != MaxFiles {
			content = bytes.Repeat(content, MaxFile)
		}
		for i := range count {
			entries = append(entries, entry{name: fmt.Sprintf("hf-demo/references/file-%d.md", i), data: content})
		}
		if err := open(write(entries, nil)); err == nil {
			t.Errorf("accepted archive over limits: %d references", count)
		}
	}
	for name, change := range map[string]func([]byte) []byte{
		"missing":       func([]byte) []byte { return nil },
		"wrong-version": func(b []byte) []byte { return bytes.Replace(b, []byte(version), []byte("1.2.4"), 1) },
		"wrong-path":    func(b []byte) []byte { return bytes.Replace(b, []byte(doc), []byte("hf-other/SKILL.md"), 1) },
		"bad-hash": func(b []byte) []byte {
			return bytes.Replace(b, []byte(fmt.Sprintf("%x", sha256.Sum256(main.data))), bytes.Repeat([]byte{'0'}, 64), 1)
		},
		"duplicate": func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"files":{`), []byte(`"files":{"hf-demo/SKILL.md":"bad",`), 1)
		},
	} {
		if err := open(write([]entry{main}, change)); err == nil {
			t.Errorf("accepted %s manifest", name)
		}
	}
	if err := open(base[:len(base)-1]); err == nil {
		t.Fatal("accepted broken ZIP")
	}
}
