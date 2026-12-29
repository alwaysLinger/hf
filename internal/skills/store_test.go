package skills

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const storeSkill = "hf-demo/SKILL.md"
const storeRef = "hf-demo/references/checks.md"

func storeFixture(version string) Bundle {
	return Bundle{Version: version, Files: map[string][]byte{
		storeSkill: []byte("---\nname: hf-demo\ndescription: demo\n---\n\n# Demo " + version + "\n"),
	}}
}

func testStore(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, ".agents", "skills")
}

func putStoreFile(t *testing.T, dir, path string, data []byte) {
	t.Helper()
	p := filepath.Join(dir, path)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0644); err != nil {
		t.Fatal(err)
	}
}

func storeFile(t *testing.T, dir, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, path))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func storeApply(t *testing.T, dir, action string, b Bundle, pinned bool) State {
	t.Helper()
	s, err := Apply(t.Context(), dir, action, b, pinned, false)
	if err != nil {
		t.Fatalf("%s: %v (%+v)", action, err, s)
	}
	return s
}

func assertStore(t *testing.T, dir string, b Bundle, pin bool, previous string) {
	t.Helper()
	s, err := Inspect(dir)
	if err != nil || len(s.Conflicts) != 0 || s.Previous != previous || s.Installed == nil ||
		s.Installed.Version != b.Version || s.Installed.Digest != Digest(b) || s.Installed.Pinned != pin ||
		len(s.Installed.Files) != len(b.Files) {
		t.Fatalf("Inspect after apply: %+v, %v", s, err)
	}
	for path, data := range b.Files {
		if !bytes.Equal(storeFile(t, dir, path), data) {
			t.Fatalf("%s: different contents", path)
		}
	}
}

func TestStoreCatalogChanges(t *testing.T) {
	b, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	dir := testStore(t)
	s := storeApply(t, dir, "install", b, false)
	if len(s.Changes) != len(b.Files) {
		t.Fatalf("listed %d changes for %d files", len(s.Changes), len(b.Files))
	}
	for i, change := range s.Changes {
		if b.Files[change.Path] == nil || change.Action != "add" || i > 0 && s.Changes[i-1].Path >= change.Path {
			t.Fatalf("unexpected change %d: %+v", i, change)
		}
	}
	name := s.Changes[0].Path
	b.Version = "999.0.0"
	b.Files[name] = append(b.Files[name], '\n')
	want := []Change{{Path: name, Action: "modify"}}
	for _, dry := range []bool{true, false} {
		state, err := Apply(t.Context(), dir, "update", b, true, dry)
		if err != nil || !slices.Equal(state.Changes, want) {
			t.Fatalf("dry=%v: %+v, %v", dry, state, err)
		}
	}
}

func TestStoreLifecycle(t *testing.T) {
	dir := testStore(t)
	a, b := storeFixture("1.0.0"), storeFixture("2.0.0")
	a.Files[storeRef] = []byte("# Checks\n")
	b.Files["hf-other/SKILL.md"] = []byte("---\nname: hf-other\ndescription: other\n---\n\n# Other\n")
	want := []Change{{Path: storeSkill, Action: "add"}, {Path: storeRef, Action: "add"}}
	s, err := Apply(t.Context(), dir, "install", a, false, true)
	if err != nil || s.Installed != nil || !slices.Equal(s.Changes, want) {
		t.Fatalf("preview: %+v %v", s, err)
	}
	if _, err := Inspect(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(t.Context(), dir, "update", a, false, false); err == nil {
		t.Fatal("update silently installed")
	}
	storeApply(t, dir, "uninstall", Bundle{}, false)
	if _, err := os.Lstat(filepath.Dir(dir)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read or empty uninstall wrote files: %v", err)
	}
	s = storeApply(t, dir, "install", a, false)
	if !slices.Equal(s.Changes, want) {
		t.Fatalf("install changes: %+v", s)
	}
	assertStore(t, dir, a, false, "")
	if s = storeApply(t, dir, "install", a, false); len(s.Changes) > 0 {
		t.Fatal(s.Changes)
	}
	if _, err := Apply(t.Context(), dir, "install", b, false, false); err == nil {
		t.Fatal("install overwrote another version")
	}
	putStoreFile(t, dir, "user/SKILL.md", []byte("personal"))
	putStoreFile(t, dir, "hf-demo/personal.md", []byte("notes"))
	want = []Change{{Path: storeSkill, Action: "modify"}, {Path: storeRef, Action: "remove"}, {Path: "hf-other/SKILL.md", Action: "add"}}
	s, err = Apply(t.Context(), dir, "update", b, true, true)
	if err != nil || !slices.Equal(s.Changes, want) {
		t.Fatalf("update preview: %+v %v", s, err)
	}
	assertStore(t, dir, a, false, "")
	storeApply(t, dir, "update", b, true)
	assertStore(t, dir, b, true, "1.0.0")
	if _, err := os.Stat(filepath.Join(dir, storeRef)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("retired file still present")
	}
	if s = storeApply(t, dir, "update", b, false); len(s.Changes) > 0 {
		t.Fatal(s.Changes)
	}
	assertStore(t, dir, b, true, "1.0.0")
	if _, err := Apply(t.Context(), dir, "update", storeFixture("3.0.0"), false, false); err == nil {
		t.Fatal("update bypassed the explicit pin")
	}
	if _, err := Apply(t.Context(), dir, "rollback", Bundle{}, false, true); err != nil {
		t.Fatal(err)
	}
	assertStore(t, dir, b, true, "1.0.0")
	storeApply(t, dir, "rollback", Bundle{}, false)
	assertStore(t, dir, a, false, "2.0.0")
	storeApply(t, dir, "uninstall", Bundle{}, false)
	storeApply(t, dir, "uninstall", Bundle{}, false)
	if s, err = Inspect(dir); err != nil || s.Installed != nil || s.Previous != "" {
		t.Fatalf("after uninstall: %+v %v", s, err)
	}
	if string(storeFile(t, dir, "user/SKILL.md")) != "personal" || string(storeFile(t, dir, "hf-demo/personal.md")) != "notes" {
		t.Fatal("unmanaged content changed")
	}
	if _, err := os.Stat(filepath.Join(dir, "hf-other")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("empty stale skill directory")
	}
}

func TestStorePinAndManifestOnly(t *testing.T) {
	dir := testStore(t)
	b := storeFixture("2.0.0")
	storeApply(t, dir, "install", b, false)
	if _, err := Apply(t.Context(), dir, "update", storeFixture("1.9.9"), false, false); err == nil {
		t.Fatal("implicit downgrade")
	}
	changed := storeFixture("2.0.0")
	changed.Files[storeRef] = []byte("new\n")
	if _, err := Apply(t.Context(), dir, "update", changed, true, false); err == nil {
		t.Fatal("different contents, same version")
	}
	if s := storeApply(t, dir, "update", b, true); !slices.Equal(s.Changes, []Change{{Path: ".hf-skills.json", Action: "modify"}}) {
		t.Fatal(s.Changes)
	}
	assertStore(t, dir, b, true, "")
	clone := testStore(t)
	lock := bytes.ReplaceAll(storeFile(t, dir, ".hf-skills.json"), []byte("\n"), []byte("\r\n"))
	putStoreFile(t, clone, ".hf-skills.json", lock)
	if s, err := Inspect(clone); !errors.Is(err, ErrManifestOnly) || s.Installed.Version != "2.0.0" || !s.Installed.Pinned {
		t.Fatalf("checkout: %+v %v", s, err)
	}
	if _, err := Apply(t.Context(), clone, "install", changed, false, false); err == nil {
		t.Fatal("different bundle for project lock")
	}
	storeApply(t, clone, "install", b, false)
	assertStore(t, clone, b, true, "")
	if !bytes.Equal(storeFile(t, clone, ".hf-skills.json"), lock) {
		t.Fatal("rewrote the checked-in project lock")
	}
}

func TestStoreUnmanagedLegacyEntry(t *testing.T) {
	const legacy = "hf-framework"
	next := Bundle{Version: "1.2.0", Files: map[string][]byte{
		"hf-assistant/SKILL.md": []byte("---\nname: hf-assistant\ndescription: demo\n---\n\n# Demo\n"),
	}}
	for _, kind := range []string{"directory", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := testStore(t)
			old := filepath.Join(dir, legacy)
			if kind == "symlink" {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				target := t.TempDir()
				if err := os.Symlink(target, old); err != nil {
					t.Skip(err)
				}
				old = target
			}
			putStoreFile(t, old, "SKILL.md", []byte("installed by npx"))
			for _, preview := range []bool{true, false} {
				state, err := Apply(t.Context(), dir, "install", next, false, preview)
				if err == nil || !slices.Equal(state.Conflicts, []string{legacy}) || !strings.Contains(err.Error(), "original installer") {
					t.Fatalf("expected actionable conflict, got %v, %v", state.Conflicts, err)
				}
				for _, name := range []string{manifestName, "hf-assistant"} {
					if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, fs.ErrNotExist) {
						t.Fatalf("%s was written: %v", name, err)
					}
				}
				if string(storeFile(t, dir, legacy+"/SKILL.md")) != "installed by npx" {
					t.Fatal("unmanaged entry changed")
				}
			}
		})
	}
}

func TestStoreConflicts(t *testing.T) {
	for _, scenario := range []string{"unknown skill", "case collision", "modified", "missing", "additional file", "corrupt manifest", "corrupt backup", "read-only", "symlink root", "symlink parent", "symlink file", "hard link", "symlink metadata"} {
		t.Run(scenario, func(t *testing.T) {
			dir := testStore(t)
			external := testStore(t)
			a, b := storeFixture("1.0.0"), storeFixture("2.0.0")
			a.Files[storeRef] = []byte("valid\n")
			b.Files[storeRef] = []byte("new\n")
			target := filepath.Join(dir, storeSkill)
			putStoreFile(t, external, storeSkill, a.Files[storeSkill])
			link := func(from, to string) {
				t.Helper()
				if err := os.Symlink(from, to); err != nil {
					if runtime.GOOS == "windows" {
						t.Skip("symlinks unavailable")
					}
					t.Fatal(err)
				}
			}
			remove := func(name string) {
				t.Helper()
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
			}
			action := "install"
			switch scenario {
			case "unknown skill":
				putStoreFile(t, dir, "hf-demo/note.md", []byte("not managed"))
			case "case collision":
				putStoreFile(t, dir, "HF-DEMO/SKILL.md", []byte("not managed"))
			case "symlink root":
				link(filepath.Dir(external), filepath.Dir(dir))
			default:
				action = "update"
				storeApply(t, dir, "install", a, false)
				switch scenario {
				case "modified":
					putStoreFile(t, dir, storeRef, []byte("manual edit"))
				case "missing":
					remove(filepath.Join(dir, storeRef))
				case "additional file":
					b.Files["hf-demo/references/local.md"] = []byte("new\n")
					putStoreFile(t, dir, "hf-demo/references/local.md", []byte("local"))
				case "corrupt manifest":
					putStoreFile(t, dir, ".hf-skills.json", []byte(`{"version":"1.0.0","files":{"../x":"bad"}}`))
				case "corrupt backup":
					putStoreFile(t, dir, ".hf-skills.previous.json", []byte("{}"))
				case "read-only":
					if runtime.GOOS == "windows" {
						t.Skip("POSIX permissions")
					}
					p := filepath.Dir(target)
					if err := os.Chmod(p, 0555); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { os.Chmod(p, 0755) })
				case "symlink file":
					remove(target)
					link(filepath.Join(external, storeSkill), target)
				case "hard link":
					remove(target)
					if err := os.Link(filepath.Join(external, storeSkill), target); err != nil {
						t.Fatal(err)
					}
				case "symlink parent":
					p := filepath.Dir(target)
					if err := os.Rename(p, p+".save"); err != nil {
						t.Fatal(err)
					}
					link(filepath.Join(external, "hf-demo"), p)
				case "symlink metadata":
					p := filepath.Join(dir, ".hf-skills.json")
					putStoreFile(t, external, ".hf-skills.json", storeFile(t, dir, ".hf-skills.json"))
					remove(p)
					link(filepath.Join(external, ".hf-skills.json"), p)
				}
			}
			for _, dry := range []bool{true, false} {
				state, err := Apply(t.Context(), dir, action, b, false, dry)
				if err == nil || len(state.Conflicts) == 0 {
					t.Fatalf("dry=%t accepted conflict %+v (%v)", dry, state, err)
				}
				if scenario == "unknown skill" && (!slices.Equal(state.Conflicts, []string{"hf-demo"}) ||
					strings.Count(err.Error(), "unmanaged directory") != 1 || len(state.Changes) != len(b.Files)) {
					t.Fatalf("expected one directory conflict and a full plan, got %+v (%v)", state, err)
				}
			}
			if !bytes.Equal(storeFile(t, external, storeSkill), a.Files[storeSkill]) {
				t.Fatal("wrote outside installation")
			}
			if action == "update" && !bytes.Equal(storeFile(t, dir, storeSkill), a.Files[storeSkill]) {
				t.Fatal("partial update")
			}
		})
	}
}

func TestStoreReadOnlyParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	for _, action := range []string{"install", "update"} {
		t.Run(action, func(t *testing.T) {
			dir := testStore(t)
			parent := filepath.Dir(filepath.Dir(dir))
			b := storeFixture("1.0.0")
			if action == "update" {
				storeApply(t, dir, "install", b, false)
				parent = filepath.Join(dir, "hf-demo")
				b.Version = "2.0.0"
				b.Files[storeRef] = []byte("new\n")
			}
			if err := os.Chmod(parent, 0555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(parent, 0755) })
			for _, dry := range []bool{true, false} {
				state, err := Apply(t.Context(), dir, action, b, false, dry)
				if !errors.Is(err, fs.ErrPermission) || len(state.Conflicts) == 0 {
					t.Fatalf("dry=%v: %+v %v", dry, state, err)
				}
			}
		})
	}
}

func TestStoreInvalidPathsAndCancel(t *testing.T) {
	dir := testStore(t)
	for _, path := range []string{"../bad", "hf-demo/../traverse", "hf-demo/other.exe", "/etc/x", "hf-demo\\SKILL.md", ".hf-skills.json"} {
		b := storeFixture("1.0.0")
		b.Files[path] = []byte("invalid")
		if _, err := Apply(t.Context(), dir, "install", b, false, false); err == nil {
			t.Fatal(path)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Apply(ctx, dir, "install", storeFixture("1.0.0"), false, false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("created store: %v", err)
	}
}

func TestStoreLock(t *testing.T) {
	dir := testStore(t)
	a := storeFixture("1.0.0")
	storeApply(t, dir, "install", a, false)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	lock, err := lockStore(root)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err := Apply(t.Context(), dir, "uninstall", Bundle{}, false, false); err == nil || !strings.Contains(err.Error(), "lock") {
		t.Fatalf("concurrent write: %v", err)
	}
	assertStore(t, dir, a, false, "")
}

func TestStoreRecovery(t *testing.T) {
	for _, interrupted := range []bool{true, false} {
		t.Run(map[bool]string{true: "crash", false: "write error"}[interrupted], func(t *testing.T) {
			dir := testStore(t)
			a, b := storeFixture("1.0.0"), storeFixture("2.0.0")
			b.Files[storeRef] = []byte("changed\n")
			storeApply(t, dir, "install", a, false)
			failed := errors.New("no space")
			hook := func(path string) error {
				if path == storeSkill {
					if interrupted {
						panic(failed)
					}
					return failed
				}
				return nil
			}
			if interrupted {
				func() {
					defer func() {
						if recover() != failed {
							t.Fatal("missing interruption")
						}
					}()
					_, _ = applyStore(t.Context(), dir, "update", b, false, false, hook)
				}()
				if _, err := Inspect(dir); !errors.Is(err, ErrPending) {
					t.Fatalf("incomplete transaction not detected: %v", err)
				}
				if _, err := Apply(t.Context(), dir, "update", b, false, true); !errors.Is(err, ErrPending) {
					t.Fatal(err)
				}
				if err := Recover(t.Context(), dir); err != nil {
					t.Fatalf("recover: %v", err)
				}
			} else {
				if _, err := applyStore(t.Context(), dir, "update", b, false, false, hook); !errors.Is(err, failed) {
					t.Fatal(err)
				}
			}
			assertStore(t, dir, a, false, "")
			if _, err := os.Stat(filepath.Join(dir, storeRef)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("added file left behind")
			}
			if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				if err == nil && strings.HasPrefix(d.Name(), ".hf-") && d.Name() != ".hf-skills.json" {
					return errors.New("leftover transaction " + d.Name())
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestStoreInterruptedAtManifest(t *testing.T) {
	// Stop after publishing every file, before verification. Unlike a panic,
	// this also exercises the kernel's cleanup of locks on process exit.
	const helper = "-test.run=^TestStoreInterruptedAtManifest$"
	a, b, c := storeFixture("1.0.0"), storeFixture("2.0.0"), storeFixture("3.0.0")
	if len(os.Args) == 4 && os.Args[1] == helper && os.Args[2] == "--" {
		dir := os.Args[3]
		_, err := applyStore(t.Context(), dir, "update", c, true, false, func(path string) error {
			if path == manifestName {
				os.Exit(77)
			}
			return nil
		})
		t.Fatalf("expected premature termination, got %v", err)
	}
	dir := testStore(t)
	storeApply(t, dir, "install", a, false)
	storeApply(t, dir, "update", b, true)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, helper, "--", dir)
	var exit *exec.ExitError
	if output, err := cmd.CombinedOutput(); !errors.As(err, &exit) || exit.ExitCode() != 77 {
		t.Fatalf("child process: %v %s", err, output)
	}
	if _, err := Inspect(dir); !errors.Is(err, ErrPending) {
		t.Fatal(err)
	}
	if err := Recover(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	assertStore(t, dir, b, true, a.Version)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err = applyStore(ctx, dir, "uninstall", Bundle{}, false, false, func(string) error {
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	assertStore(t, dir, b, true, a.Version)
	storeApply(t, dir, "rollback", Bundle{}, false)
	assertStore(t, dir, a, false, b.Version)
}

func TestStoreDoNotResumeOverManualEdit(t *testing.T) {
	dir := testStore(t)
	a, b := storeFixture("1.0.0"), storeFixture("2.0.0")
	storeApply(t, dir, "install", a, false)
	func() {
		defer func() { _ = recover() }()
		_, _ = applyStore(t.Context(), dir, "update", b, false, false, func(string) error { panic("crash") })
	}()
	putStoreFile(t, dir, storeSkill, []byte("changed by user\n"))
	if err := Recover(t.Context(), dir); err == nil {
		t.Fatal("overwrote manual edit after crash")
	}
	if !bytes.Equal(storeFile(t, dir, storeSkill), []byte("changed by user\n")) {
		t.Fatal("lost manual edit")
	}
}

func TestStoreInvalidJournal(t *testing.T) {
	dir := testStore(t)
	a := storeFixture("1.0.0")
	storeApply(t, dir, "install", a, false)
	for _, path := range []string{"../user-note.md", "hf-demo/../user-note.md", "hf-demo/local.md", ".hf-skills.txn.json"} {
		j := storeJournal{ID: storeHash([]byte("test")), Changes: []storeChange{{Path: path, New: storeHash(a.Files[storeSkill])}}}
		j.Checksum = j.sum()
		putStoreFile(t, dir, journalName, storeJSON(j))
		if err := Recover(t.Context(), dir); err == nil {
			t.Fatal("accepted unsafe journal", path)
		}
	}
	putStoreFile(t, dir, journalName, []byte("{"))
	if _, err := Apply(t.Context(), dir, "uninstall", Bundle{}, false, false); err == nil {
		t.Fatal("ignored corrupt journal")
	}
	if err := os.Remove(filepath.Join(dir, journalName)); err != nil {
		t.Fatal(err)
	}
	assertStore(t, dir, a, false, "")
}
