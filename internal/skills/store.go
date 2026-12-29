package skills

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"golang.org/x/mod/semver"
)

const (
	manifestName = ".hf-skills.json"
	backupName   = ".hf-skills.previous.json"
)

// ErrManifestOnly identifies a project checkout that contains just the lock.
// Only install can resolve it, with the same package version and digest.
var ErrManifestOnly = errors.New("skills manifest only; run hf skills install to restore its locked version")

// Disk metadata includes its own checksum so accidental changes to policy
// fields such as pinned are detectable independently of the package digest.
type storeManifest struct {
	Manifest
	Checksum string `json:"checksum"`
}

type storeBackup struct {
	Lock  storeManifest     `json:"manifest"`
	Files map[string][]byte `json:"files"`
}

func storeHash(data []byte) string {
	if data == nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func storeJSON(v any) []byte {
	// Only built-in scalar, byte slice and string-keyed map types are stored.
	data, _ := json.MarshalIndent(v, "", "  ")
	return append(data, '\n')
}

func readStoreJSON(data []byte, dst any) error {
	if err := json.Unmarshal(data, dst); err != nil {
		return err
	}
	if !bytes.Equal(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), storeJSON(dst)) {
		return errors.New("unexpected, duplicate or non-canonical fields")
	}
	return nil
}

func newStoreManifest(b Bundle, pinned bool) storeManifest {
	m := Manifest{Version: b.Version, Pinned: pinned, Files: make(map[string]string, len(b.Files))}
	for name, data := range b.Files {
		m.Files[name] = storeHash(data)
	}
	m.Digest = ManifestDigest(m.Version, m.Files)
	return storeManifest{m, storeHash(storeJSON(m))}
}

func validStoreHash(s string) bool {
	_, err := hex.DecodeString(s)
	return len(s) == sha256.Size*2 && err == nil && strings.ToLower(s) == s
}

func (m storeManifest) validate() error {
	if !ValidVersion(m.Version) || len(m.Files) == 0 || len(m.Files) > MaxFiles ||
		m.Digest != ManifestDigest(m.Version, m.Files) || m.Checksum != storeHash(storeJSON(m.Manifest)) {
		return errors.New("damaged skills manifest or checksum")
	}
	for name, sum := range m.Files {
		skill, _, _ := strings.Cut(name, "/")
		if !ValidPath(name) || !validStoreHash(sum) || m.Files[skill+"/SKILL.md"] == "" {
			return fmt.Errorf("invalid manifest entry %.160q", name)
		}
	}
	return nil
}

func (b storeBackup) bundle() Bundle { return Bundle{Version: b.Lock.Version, Files: b.Files} }

type storeView struct {
	State
	current  storeBackup
	previous *storeBackup
	raw      map[string][]byte // byte-for-byte originals, including metadata
}

func (v *storeView) conflict(name string, err error) error {
	if !slices.Contains(v.Conflicts, name) {
		v.Conflicts = append(v.Conflicts, name)
	}
	return fmt.Errorf("skills conflict at %s: %w", name, err)
}

func (v *storeView) read(root *os.Root) error {
	v.raw = make(map[string][]byte)
	for _, file := range []string{manifestName, backupName} {
		data, err := storeRead(root, file)
		if err != nil {
			return v.conflict(file, err)
		}
		if data == nil {
			continue
		}
		v.raw[file] = data
		if file == manifestName {
			m := &v.current.Lock
			if err = readStoreJSON(data, m); err == nil {
				err = m.validate()
			}
			if err != nil {
				return v.conflict(file, err)
			}
			v.Installed = &m.Manifest
		} else {
			b := new(storeBackup)
			if err = readStoreJSON(data, b); err == nil {
				err = b.Lock.validate()
			}
			if err == nil {
				err = ValidateBundle(b.bundle())
			}
			if err == nil && (v.Installed == nil || Digest(b.bundle()) != b.Lock.Digest || b.Lock.Version == v.Installed.Version) {
				err = errors.New("invalid previous version")
			}
			if err != nil {
				return v.conflict(file, err)
			}
			v.previous = b
			v.Previous = b.Lock.Version
		}
	}
	if v.Installed == nil {
		return nil
	}
	// A checked-in project lock with *no* managed directories may be
	// materialized, but only by install with the exact locked contents.
	lockOnly := v.previous == nil
	for _, name := range Names(v.Installed.Files) {
		if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			lockOnly = false
			break
		}
	}
	if lockOnly {
		v.Conflicts = slices.Sorted(maps.Keys(v.Installed.Files))
		return ErrManifestOnly
	}
	v.current.Files = map[string][]byte{}
	var errs []error
	total := 0
	for _, name := range slices.Sorted(maps.Keys(v.Installed.Files)) {
		data, err := storeRead(root, name)
		if err == nil && storeHash(data) != v.Installed.Files[name] {
			err = errors.New("missing or modified file; restore it before changing skills")
		}
		if err != nil {
			errs = append(errs, v.conflict(name, err))
			continue
		}
		total += len(data)
		if total > MaxBytes {
			return v.conflict(name, errors.New("installed skills exceed the package size limit"))
		}
		v.raw[name] = data
		v.current.Files[name] = data
	}
	if len(errs) == 0 {
		if err := ValidateBundle(v.current.bundle()); err != nil {
			return v.conflict(manifestName, err)
		}
	}
	return errors.Join(errs...)
}

// Inspect never creates a directory, takes a write lock, or performs recovery.
func Inspect(dir string) (State, error) {
	var v storeView
	root, err := openStore(dir, storeExisting)
	if errors.Is(err, fs.ErrNotExist) {
		return v.State, nil
	}
	if err != nil {
		err = v.conflict(dir, err)
		return v.State, err
	}
	defer root.Close()
	if err = storePending(root); err == nil {
		err = v.read(root)
	}
	return v.State, err
}

func (v *storeView) plan(action string, bundle Bundle, pinned bool) (map[string][]byte, error) {
	next := make(map[string][]byte)
	if action == "uninstall" {
		return next, nil
	}
	if action == "rollback" {
		if v.previous == nil {
			return nil, errors.New("no verified previous skills to restore")
		}
		bundle, pinned = v.previous.bundle(), v.previous.Lock.Pinned
	}
	m := v.Installed
	if action == "update" && m == nil {
		return nil, errors.New("skills are not installed; run hf skills install first")
	}
	if m != nil {
		switch {
		case m.Version == bundle.Version:
			if m.Digest != Digest(bundle) {
				return nil, v.conflict(manifestName, errors.New("same version with different content"))
			}
			pinned = pinned || m.Pinned
		case action == "install":
			return nil, fmt.Errorf("skills %s already installed; run hf skills update", m.Version)
		case action == "update" && !pinned && (m.Pinned || semver.Compare("v"+bundle.Version, "v"+m.Version) < 0):
			return nil, fmt.Errorf("cannot automatically replace skills %s with %s; specify --version explicitly", m.Version, bundle.Version)
		}
		if m.Version != bundle.Version {
			next[backupName] = storeJSON(v.current)
		} else if v.previous != nil {
			next[backupName] = v.raw[backupName]
		}
	}
	maps.Copy(next, bundle.Files)
	if m != nil && m.Version == bundle.Version && m.Pinned == pinned {
		next[manifestName] = v.raw[manifestName]
	} else {
		next[manifestName] = storeJSON(newStoreManifest(bundle, pinned))
	}
	return next, nil
}

func (v *storeView) checkChanges(root *os.Root, changes []storeChange) error {
	var errs []error
	if root != nil && len(changes) > 0 {
		if err := storeWritable(root); err != nil {
			errs = append(errs, v.conflict(root.Name(), err))
		}
	}
	var manifest *Change
	for _, change := range changes {
		name := change.Path
		action := "modify"
		switch {
		case change.Old == "":
			action = "add"
		case change.New == "":
			action = "remove"
		}
		if ValidPath(name) {
			v.Changes = append(v.Changes, Change{Path: name, Action: action})
		} else if name == manifestName {
			manifest = &Change{Path: name, Action: action}
		}
		if root == nil {
			continue
		}
		// A managed rename removes the old entry in this transaction. An
		// external installation (including a link) would remain discoverable.
		const legacy = "hf-framework/SKILL.md"
		if name == "hf-assistant/SKILL.md" && action == "add" && v.raw[legacy] == nil {
			if _, err := root.Lstat(legacy); !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, v.conflict("hf-framework", errors.New("check the old entry, back up edits and remove it with the original installer before installing hf-assistant")))
			}
		}
		skill, _, ok := strings.Cut(name, "/")
		if ok && (v.Installed == nil || v.Installed.Files[skill+"/SKILL.md"] == "") {
			// Keep the per-file plan but report a blocked directory only once.
			if slices.Contains(v.Conflicts, skill) {
				continue
			}
			if _, err := root.Lstat(skill); err == nil {
				errs = append(errs, v.conflict(skill, errors.New("unmanaged directory; move it before installing")))
				continue
			}
		}
		parent, err := storeParent(root, name, storePreview)
		if errors.Is(err, fs.ErrNotExist) && action == "add" {
			continue
		}
		if err == nil {
			if err = storeWritable(parent); err == nil {
				info, e := parent.Lstat(path.Base(name))
				switch {
				case e == nil && action == "add":
					err = errors.New("unmanaged file exists")
				case e == nil && info.Mode().Perm()&0222 == 0:
					err = fs.ErrPermission
				case e != nil && (action != "add" || !errors.Is(e, fs.ErrNotExist)):
					err = e
				}
			}
			parent.Close()
		}
		if err != nil {
			errs = append(errs, v.conflict(name, err))
		}
	}
	if len(v.Changes) == 0 && manifest != nil {
		v.Changes = append(v.Changes, *manifest)
	}
	return errors.Join(errs...)
}

// Apply returns the pre-operation state and a stable plan for both dry and
// real runs. Writes re-read the installation and version pin under the lock.
func Apply(ctx context.Context, dir, action string, bundle Bundle, pinned, dryRun bool) (State, error) {
	return applyStore(ctx, dir, action, bundle, pinned, dryRun, nil)
}

func applyStore(ctx context.Context, dir, action string, bundle Bundle, pinned, dryRun bool, after func(string) error) (State, error) {
	var v storeView
	if err := ctx.Err(); err != nil {
		return v.State, err
	}
	switch action {
	case "install", "update":
		if err := ValidateBundle(bundle); err != nil {
			return v.State, err
		}
	case "uninstall", "rollback":
	default:
		return v.State, fmt.Errorf("unknown skills operation %q", action)
	}
	mode := storeExisting
	if action == "install" {
		mode = storeCreate
		if dryRun {
			mode = storePreview
		}
	}
	root, err := openStore(dir, mode)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		err = v.conflict(dir, err)
		return v.State, err
	}
	if root != nil {
		defer root.Close()
		if !dryRun {
			lock, e := lockStore(root)
			if e != nil {
				return v.State, fmt.Errorf("cannot lock %s: %w", dir, e)
			}
			defer lock.Close()
			if err = recoverStore(root); err != nil {
				return v.State, err
			}
		} else if err = storePending(root); err != nil {
			return v.State, err
		}
		if err = v.read(root); err != nil {
			if !errors.Is(err, ErrManifestOnly) || action != "install" || v.Installed == nil || v.Installed.Digest != Digest(bundle) {
				return v.State, err
			}
			v.Conflicts = nil
		}
	}
	next, err := v.plan(action, bundle, pinned)
	if err != nil {
		return v.State, err
	}
	changes := storeChanges(v.raw, next)
	err = v.checkChanges(root, changes)
	if err != nil || dryRun || len(changes) == 0 {
		return v.State, err
	}
	if err = commitStore(ctx, root, changes, v.raw, next, after); err != nil {
		return v.State, fmt.Errorf("skills %s: %w", action, err)
	}
	return v.State, nil
}
