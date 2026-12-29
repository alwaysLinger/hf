package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/internal/skills"
	"golang.org/x/mod/sumdb/dirhash"
)

func TestSkillsSyntax(t *testing.T) {
	for _, arg := range []string{"", "install --offline -g --agent claude", "update --check --json", "install --version=1.0.0", "uninstall --global --dry-run", "update --rollback"} {
		if _, err := parseSkills(strings.Fields(arg)); err != nil {
			t.Errorf("%s: %v", arg, err)
		}
	}
	for _, arg := range []string{"upgrade", "install --json --json", "install --global -g", "update --version=dev", "update --agent unknown", "install --version", "install --check", "update --rollback --check", "install --rollback", "uninstall --offline", "--dry-run", "update --version 1.0.0 --rollback", "install --from --offline", "update --force", "--agent a/b", "install --global=yes"} {
		if _, err := parseSkills(strings.Fields(arg)); err == nil {
			t.Errorf("accepted %q", arg)
		}
	}
	for _, name := range []string{"skills", "skills install", "skills uninstall", "skills update"} {
		var out bytes.Buffer
		if err := writeHelp(&out, strings.Fields(name)); err != nil || !strings.Contains(out.String(), "hf "+name) {
			t.Fatal(out.String(), err)
		}
		if name == "skills install" && (!strings.Contains(out.String(), "hf-assistant") || !strings.Contains(out.String(), "npx")) {
			t.Fatal("missing installer migration guidance", out.String())
		}
		if name == "skills update" && !strings.Contains(out.String(), "Back up") {
			t.Fatal("missing local edit guidance", out.String())
		}
	}
}

func skillHome(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	for _, key := range []string{"HF_SKILLS_INDEX", "HF_SKILLS_PUBLIC_KEY", "HF_SKILLS_TOKEN"} {
		t.Setenv(key, "")
	}
	return dir
}

func skillsCommand(t *testing.T, client *http.Client, fail bool, args ...string) skillReport {
	t.Helper()
	var out bytes.Buffer
	err := runSkills(t.Context(), &out, append(args, "--json"), client)
	if (err != nil) != fail {
		t.Fatalf("%v: err=%v, stdout=%.240s", args, err, out.String())
	}
	var got skillReport
	if e := json.Unmarshal(out.Bytes(), &got); e != nil {
		t.Fatal(args, e, err, out.String())
	}
	if fail && got.Status != "error" {
		t.Errorf("expected JSON error: %+v", got)
	}
	return got
}

func bundledSkills(t *testing.T) skills.Bundle {
	t.Helper()
	b, err := skills.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSkillsScopes(t *testing.T) {
	home := skillHome(t)
	project := t.TempDir()
	sub := filepath.Join(project, "modules", "orders")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	skillsCommand(t, nil, true, "install")
	mod := []byte("module example.org/app\n\ngo 1.26.0\nrequire github.com/hyperf/hf v1.0.0\n")
	if err := os.WriteFile(filepath.Join(project, "go.mod"), mod, 0644); err != nil {
		t.Fatal(err)
	}
	b := bundledSkills(t)
	if got := skillsCommand(t, nil, false, "install", "--dry-run"); len(got.Changes) != len(b.Files) {
		t.Fatal("bad plan", len(got.Changes))
	}
	if _, err := os.Stat(filepath.Join(project, ".agents")); !os.IsNotExist(err) {
		t.Fatal("preview wrote files")
	}
	got := skillsCommand(t, nil, false, "install")
	if got.InstalledVersion != b.Version || got.Scope != "project" || !slices.Equal(got.Names, []string{"hf-assistant"}) {
		t.Fatal(got)
	}
	var text bytes.Buffer
	if err := runSkills(t.Context(), &text, nil, nil); err != nil || !strings.Contains(text.String(), "installed "+b.Version+" (1 skill)\n") {
		t.Fatal(text.String(), err)
	}
	if len(skillsCommand(t, nil, false, "install", "--offline").Changes) != 0 {
		t.Fatal("not idempotent")
	}
	skillsCommand(t, nil, false, "install", "--agent", "claude", "-g")
	globalPath := filepath.Join(home, ".claude", "skills", "hf-assistant", "SKILL.md")
	if _, err := os.Stat(globalPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("go.mod", []byte("module example.org/inner\n"), 0600); err != nil {
		t.Fatal(err)
	}
	skillsCommand(t, nil, true, "uninstall")
	t.Chdir(project)
	skillsCommand(t, nil, false, "uninstall")
	skillsCommand(t, nil, false, "uninstall")
	if _, err := os.Stat(globalPath); err != nil {
		t.Fatal("project operation touched global scope", err)
	}
	skillsCommand(t, nil, false, "uninstall", "--agent=claude", "--global")
	if data, err := os.ReadFile("go.mod"); err != nil || !bytes.Equal(data, mod) {
		t.Fatal("modified application")
	}
}

func TestSkillsOnline(t *testing.T) {
	home := skillHome(t)
	t.Chdir(t.TempDir())
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b := bundledSkills(t)
	current := b.Version
	var major, minor, patch uint64
	if _, err := fmt.Sscanf(current, "%d.%d.%d", &major, &minor, &patch); err != nil {
		t.Fatal(err)
	}
	b.Version = fmt.Sprintf("%d.%d.%d", major, minor, patch+1)
	key := "hf-assistant/references/hf-http.md"
	b.Files[key] = append(b.Files[key], []byte("\nUpdated instructions.\n")...)
	archive, err := skills.BuildArchive(b)
	if err != nil {
		t.Fatal(err)
	}
	idx := skills.Index{Format: skills.IndexFormat, Sequence: 4, Expires: time.Now().UTC().Add(time.Hour), Releases: []skills.Release{{Version: b.Version, MinProtocol: 1, MaxProtocol: 1, SHA256: fmt.Sprintf("%x", sha256.Sum256(archive)), Size: int64(len(archive)), Notes: "test"}}}
	signed, err := skills.SignIndex(idx, priv)
	if err != nil {
		t.Fatal(err)
	}
	var broken atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			w.Write(signed)
		case "/hf-skills-" + b.Version + ".zip":
			data := archive
			switch broken.Load() {
			case 1:
				w.Header().Set("Content-Length", fmt.Sprint(len(archive)))
				data = archive[:len(archive)/2]
			case 2:
				data = bytes.Clone(archive)
				data[len(data)/2] ^= 1
			}
			w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	skillsCommand(t, nil, false, "install", "-g", "--offline")
	t.Setenv("HF_SKILLS_PUBLIC_KEY", base64.StdEncoding.EncodeToString(pub))
	t.Setenv("HF_SKILLS_INDEX", srv.URL+"/index.json")
	client := srv.Client()
	if got := skillsCommand(t, client, false, "update", "--check", "-g"); !got.UpdateAvailable || got.InstalledVersion != current || got.TargetVersion != b.Version {
		t.Fatal(got)
	}
	for _, failure := range []int32{1, 2} {
		broken.Store(failure)
		skillsCommand(t, client, true, "update", "-g")
		// A partial or mismatched archive must not change the installation or be reusable offline.
		if got := skillsCommand(t, nil, false, "update", "-g", "--offline"); got.Status != "unchanged" || got.InstalledVersion != current || got.Previous != "" {
			t.Fatalf("failed download affected local state: %+v", got)
		}
	}
	broken.Store(0)
	if got := skillsCommand(t, client, false, "update", "--dry-run", "-g"); len(got.Changes) != 1 {
		t.Fatal(got)
	}
	if got := skillsCommand(t, client, false, "update", "-g"); got.InstalledVersion != b.Version {
		t.Fatal(got)
	}
	path := filepath.Join(home, ".agents", "skills", key)
	if body, err := os.ReadFile(path); err != nil || !bytes.Equal(body, b.Files[key]) {
		t.Fatal("upgrade mismatch", err)
	}
	srv.Close()
	skillsCommand(t, client, true, "update", "-g")
	if got := skillsCommand(t, nil, false, "update", "-g", "--rollback"); got.InstalledVersion != current {
		t.Fatal(got)
	}
	if got := skillsCommand(t, nil, false, "update", "-g", "--offline"); got.InstalledVersion != b.Version {
		t.Fatal(got)
	}
	if err := os.WriteFile(path, []byte("personal changes"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := skillsCommand(t, nil, true, "uninstall", "-g"); len(got.Conflicts) == 0 {
		t.Fatal("missing conflicts")
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != "personal changes" {
		t.Fatal("lost user edits")
	}
}

func TestSkillsModuleArchive(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hf.zip")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	prefix := "github.com/hyperf/hf@v1.2.0/"
	for path, contents := range map[string]string{
		"skills/catalog.version":                 "1.2.0\n",
		"skills/hf-demo/SKILL.md":                "---\nname: hf-demo\ndescription: example\n---\n\nTest.",
		"skills/hf-demo/references/example.md":   "# Example",
		"skills/embed.go":                        "package skills",
		"internal/skills/testdata/manifest.json": "{}",
	} {
		w, err := z.Create(prefix + path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = fmt.Fprint(w, contents); err != nil {
			t.Fatal(err)
		}
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	sum, err := dirhash.HashZip(file, dirhash.Hash1)
	if err != nil {
		t.Fatal(err)
	}
	got, err := moduleSkills(file, "v1.2.0", sum)
	if err != nil || len(got.Files) != 2 || got.Version != "1.2.0" || string(got.Files["hf-demo/references/example.md"]) != "# Example" {
		t.Fatal(got, err)
	}
	if _, err := moduleSkills(file, "v1.2.0", "h1:tampered"); err == nil {
		t.Fatal("bad sum accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := onlineModuleSkills(ctx); err == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestSkillsPinAndProjectLock(t *testing.T) {
	home := skillHome(t)
	t.Chdir(home)
	if err := os.WriteFile("go.mod", []byte("module github.com/hyperf/hf\n"), 0644); err != nil {
		t.Fatal(err)
	}
	skillsCommand(t, nil, true, "install")
	project := t.TempDir()
	t.Chdir(project)
	if err := os.WriteFile("go.mod", []byte("module github.com/hyperf/hf\n"), 0644); err != nil {
		t.Fatal(err)
	}
	b := bundledSkills(t)
	current := b.Version
	if got := skillsCommand(t, nil, false, "install", "--version", current, "--offline"); !got.Pinned || got.InstalledVersion != current {
		t.Fatal("missing version pin")
	}
	if got := skillsCommand(t, nil, false, "update"); got.Status != "pinned" {
		t.Fatal(got)
	}
	skillsCommand(t, nil, true, "update", "--from", "untrusted")
	lock, err := os.ReadFile(".agents/skills/.hf-skills.json")
	if err != nil {
		t.Fatal(err)
	}
	copyDir := t.TempDir()
	t.Chdir(copyDir)
	if err := os.MkdirAll(".agents/skills", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("go.mod", []byte("module github.com/hyperf/hf\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".agents/skills/.hf-skills.json", lock, 0644); err != nil {
		t.Fatal(err)
	}
	got := skillsCommand(t, nil, false, "install", "--offline")
	if !got.Pinned || got.InstalledVersion != current || !slices.Equal(got.Names, skills.Names(b.Files)) || len(got.Changes) != len(b.Files) {
		t.Fatalf("incorrect lock restoration %v %d %d", got.Pinned, len(got.Names), len(got.Changes))
	}
}

func TestSkillsFromSignedFile(t *testing.T) {
	home := skillHome(t)
	t.Chdir(t.TempDir())
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// A small fixture in the original multi-skill layout. The lifecycle script
	// can also exercise the complete 1.0.5 catalog with an actual previous CLI.
	const oldPath = "hf-http/SKILL.md"
	b := skills.Bundle{Version: "1.0.5", Files: map[string][]byte{
		oldPath:                        []byte("---\nname: hf-http\ndescription: demo\n---\n\nExample.\n"),
		"hf-http/references/checks.md": []byte("Previous checks.\n"),
		"hf-project/SKILL.md":          []byte("---\nname: hf-project\ndescription: project\n---\n\nPrevious project guide.\n"),
	}}
	data, err := skills.BuildArchive(b)
	if err != nil {
		t.Fatal(err)
	}
	index, err := skills.SignIndex(skills.Index{Format: skills.IndexFormat, Sequence: 1, Expires: time.Now().UTC().Add(time.Hour),
		Releases: []skills.Release{{Version: b.Version, MinProtocol: 1, MaxProtocol: 1, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}}}, key)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := skills.Offline(index, b.Version, data)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("test.hfskills", raw, 0600); err != nil {
		t.Fatal(err)
	}
	skillsCommand(t, nil, true, "install", "--from", "test.hfskills", "-g")
	t.Setenv("HF_SKILLS_PUBLIC_KEY", base64.StdEncoding.EncodeToString(pub))
	current := bundledSkills(t)
	plan := skillsCommand(t, nil, false, "install", "--from", "test.hfskills", "--dry-run", "-g")
	if plan.Status != "preview" || plan.TargetVersion != b.Version || plan.Pinned || len(plan.Changes) != len(b.Files) {
		t.Fatal("unexpected signed import preview", plan)
	}
	skillsCommand(t, nil, true, "install", "--from", "test.hfskills", "--version", current.Version, "-g")
	got := skillsCommand(t, nil, false, "install", "--from", "test.hfskills", "--version", b.Version, "-g")
	if got.InstalledVersion != b.Version || !got.Pinned || !slices.Equal(got.Names, []string{"hf-http", "hf-project"}) {
		t.Fatal(got)
	}
	var text bytes.Buffer
	if err := runSkills(t.Context(), &text, []string{"-g"}, nil); err != nil || !strings.Contains(text.String(), "installed "+b.Version+" (2 skills) [pinned]\n") {
		t.Fatal(text.String(), err)
	}
	skillsCommand(t, nil, true, "install", "--offline", "-g")
	if got := skillsCommand(t, nil, false, "-g"); got.InstalledVersion != b.Version {
		t.Fatal("failed request affected installation")
	}
	t.Setenv("HF_SKILLS_PUBLIC_KEY", "")
	if got := skillsCommand(t, nil, false, "update", "--offline", "-g"); got.Status != "pinned" {
		t.Fatal("ignored existing pin", got)
	}
	checkSkillsMigration(t, filepath.Join(home, ".agents", "skills"), b, true)
}

func TestSkillsEntryRename(t *testing.T) {
	root := filepath.Join(skillHome(t), ".agents", "skills")
	t.Chdir(t.TempDir())
	// Seed an unpinned single-entry installation using the previous catalog layout.
	old := skills.Bundle{Version: "1.1.9", Files: map[string][]byte{
		"hf-framework/SKILL.md":              []byte("---\nname: hf-framework\ndescription: HF application development\n---\n\n# HF\n"),
		"hf-framework/references/hf-http.md": []byte("# HTTP\n"),
	}}
	if _, err := skills.Apply(t.Context(), root, "install", old, false, false); err != nil {
		t.Fatal(err)
	}
	checkSkillsMigration(t, root, old, false)
}

func TestSkillsUnmanagedEntry(t *testing.T) {
	// An installation made by another tool has no hf manifest.
	dir := filepath.Join(skillHome(t), ".agents", "skills", "hf-framework")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "SKILL.md")
	if err := os.WriteFile(entry, []byte("unmanaged"), 0644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runSkills(t.Context(), &out, []string{"update", "--offline", "-g"}, nil); err == nil || !strings.Contains(err.Error(), "npx skills") {
		t.Fatal("missing installer guidance", err)
	}
	skillsCommand(t, nil, false, "uninstall", "-g")
	if data, err := os.ReadFile(entry); err != nil || string(data) != "unmanaged" {
		t.Fatal("changed unmanaged skill", err)
	}
}

func checkSkillsMigration(t *testing.T, root string, b skills.Bundle, pinned bool) {
	t.Helper()
	current := bundledSkills(t)
	names := skills.Names(b.Files)
	oldPath := names[0] + "/SKILL.md"
	old := filepath.Join(root, oldPath)
	entry := filepath.Join(root, "hf-assistant", "SKILL.md")
	update := []string{"update", "--offline", "-g"}
	if pinned {
		update = append(update, "--version", current.Version)
	}
	verify := func(path string, want []byte) {
		t.Helper()
		if body, err := os.ReadFile(path); err != nil || !bytes.Equal(body, want) {
			t.Fatalf("unexpected contents of %s: %v", path, err)
		}
	}
	user := []byte("user-owned file")
	if err := os.WriteFile(old, user, 0644); err != nil {
		t.Fatal(err)
	}
	if got := skillsCommand(t, nil, true, update...); !slices.Equal(got.Conflicts, []string{oldPath}) {
		t.Fatal("missing local edit conflict", got)
	}
	var text bytes.Buffer
	if err := runSkills(t.Context(), &text, append(update, "--dry-run"), nil); err == nil || !strings.Contains(err.Error(), "restore it") {
		t.Fatal("missing local edit guidance", err)
	}
	verify(old, user)
	if err := os.WriteFile(old, b.Files[oldPath], 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Dir(entry), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, user, 0644); err != nil {
		t.Fatal(err)
	}
	if got := skillsCommand(t, nil, true, update...); !slices.Equal(got.Conflicts, []string{"hf-assistant"}) {
		t.Fatal("unmanaged directory was not reported", got)
	}
	verify(entry, user)
	verify(old, b.Files[oldPath])
	// Moving the user's directory out of the way must allow a clean retry.
	if err := os.Rename(filepath.Dir(entry), filepath.Join(root, "third-party")); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(filepath.Dir(old), "personal.md")
	if err := os.WriteFile(note, user, 0644); err != nil {
		t.Fatal(err)
	}
	preview := skillsCommand(t, nil, false, append(update, "--dry-run")...)
	if preview.Status != "preview" || len(preview.Changes) != len(current.Files)+len(b.Files) {
		t.Fatal("incomplete upgrade plan", preview)
	}
	verify(old, b.Files[oldPath])
	got := skillsCommand(t, nil, false, update...)
	if !slices.Equal(preview.Changes, got.Changes) || got.Pinned != pinned || got.Previous != b.Version ||
		got.InstalledVersion != current.Version || !slices.Equal(got.Names, []string{"hf-assistant"}) {
		t.Fatal("upgrade differs from preview", got)
	}
	for path := range b.Files {
		if _, err := os.Stat(filepath.Join(root, path)); !os.IsNotExist(err) {
			t.Fatal("retired file still present", path, err)
		}
	}
	// Personal files survive migration. A rollback must not take over their directory.
	rollback := []string{"update", "--rollback", "-g"}
	text.Reset()
	if err := runSkills(t.Context(), &text, rollback, nil); err == nil || !strings.Contains(err.Error(), "move it") || !strings.Contains(text.String(), "conflict "+names[0]+"\n") {
		t.Fatal("missing rollback conflict guidance", text.String(), err)
	}
	verify(note, user)
	verify(entry, current.Files["hf-assistant/SKILL.md"])
	saved := filepath.Join(filepath.Dir(root), "saved")
	if err := os.Rename(filepath.Dir(old), saved); err != nil {
		t.Fatal(err)
	}
	text.Reset()
	if err := runSkills(t.Context(), &text, rollback, nil); err != nil || !strings.Contains(text.String(), "\n"+names[0]+"\n") || strings.Contains(text.String(), "\nhf-assistant\n") {
		t.Fatal("unexpected restored name", text.String(), err)
	}
	if got := skillsCommand(t, nil, false, "-g"); got.InstalledVersion != b.Version || got.Pinned != pinned || !slices.Equal(got.Names, names) {
		t.Fatal("rollback lost the prior installation", got)
	}
	for path, data := range b.Files {
		verify(filepath.Join(root, path), data)
	}
	skillsCommand(t, nil, false, "uninstall", "-g")
	for _, file := range []string{old, entry} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatal("left a managed file behind", file, err)
		}
	}
	verify(filepath.Join(root, "third-party", "SKILL.md"), user)
	verify(filepath.Join(saved, "personal.md"), user)
}
