package skills

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
)

const (
	journalName = ".hf-skills.txn.json"
	cleanupName = ".hf-skills.cleanup.json"
)

var ErrPending = errors.New("unfinished skills transaction; retry a write command to recover")

type storeChange struct {
	Path string
	Old  string
	New  string
}

func storeChanges(before, after map[string][]byte) []storeChange {
	paths := maps.Clone(after)
	maps.Copy(paths, before)
	delete(paths, manifestName)
	delete(paths, backupName)
	// Publish the manifest last, even for removal. Use the same deterministic
	// file order for previews, journal records, replacement and verification.
	var changes []storeChange
	for _, name := range append(slices.Sorted(maps.Keys(paths)), backupName, manifestName) {
		if !bytes.Equal(before[name], after[name]) {
			changes = append(changes, storeChange{name, storeHash(before[name]), storeHash(after[name])})
		}
	}
	return changes
}

type storeJournal struct {
	ID       string
	Changes  []storeChange
	Checksum string
}

func (j storeJournal) sum() string {
	j.Checksum = ""
	return storeHash(storeJSON(j))
}

func (j storeJournal) files(index int) (string, string) {
	stem := fmt.Sprintf(".hf-%s-%d", j.ID, index)
	return stem + ".old", stem + ".new"
}

func readJournal(root *os.Root, name string) (*storeJournal, error) {
	data, err := storeRead(root, name)
	if err != nil || data == nil {
		return nil, err
	}
	var j storeJournal
	if err = readStoreJSON(data, &j); err != nil {
		return nil, err
	}
	if !validStoreHash(j.ID) || j.Checksum != j.sum() || len(j.Changes) == 0 || len(j.Changes) > 2*MaxFiles+2 {
		return nil, errors.New("damaged skills transaction journal")
	}
	seen := map[string]bool{}
	for _, c := range j.Changes {
		if seen[c.Path] || (!ValidPath(c.Path) && c.Path != manifestName && c.Path != backupName) || c.Old == c.New ||
			c.Old != "" && !validStoreHash(c.Old) || c.New != "" && !validStoreHash(c.New) {
			return nil, errors.New("invalid skills transaction entry")
		}
		seen[c.Path] = true
	}
	return &j, nil
}

func storePending(root *os.Root) error {
	for _, name := range []string{journalName, cleanupName} {
		if _, err := root.Lstat(name); err == nil {
			return ErrPending
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Recover is for write commands that need to query the version before they
// choose a package. Apply also checks for an interruption while holding its lock.
func Recover(ctx context.Context, dir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := openStore(dir, storeExisting)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if err = storePending(root); !errors.Is(err, ErrPending) {
		return err
	}
	lock, err := lockStore(root)
	if err != nil {
		return fmt.Errorf("cannot lock %s: %w", dir, err)
	}
	defer lock.Close()
	return recoverStore(root)
}

func (j *storeJournal) stage(root *os.Root, i int, before, after []byte) error {
	c := j.Changes[i]
	dir, err := storeParent(root, c.Path, storeCreate)
	if err != nil {
		return err
	}
	defer dir.Close()
	old, next := j.files(i)
	if before != nil {
		info, e := dir.Lstat(path.Base(c.Path))
		if e != nil {
			return e
		}
		if err = writeStoreFile(dir, old, before, info.Mode().Perm()); err != nil {
			return err
		}
	}
	if after != nil {
		mode := fs.FileMode(0644)
		if c.Path == backupName {
			mode = 0600
		}
		if err = writeStoreFile(dir, next, after, mode); err != nil {
			return err
		}
	}
	return syncStore(dir)
}

// Each destination is either its recorded old version or the prepared new
// version. A third value may be a user's edit; never overwrite it on recovery.
func (j *storeJournal) move(root *os.Root, i int, undo bool) error {
	c := j.Changes[i]
	old, next := j.files(i)
	if undo {
		c.Old, c.New, next = c.New, c.Old, old
	}
	dir, err := storeParent(root, c.Path, storeExisting)
	if undo && errors.Is(err, fs.ErrNotExist) && c.New == "" {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	base := path.Base(c.Path)
	data, err := readStoreFile(dir, base, 2*MaxBytes)
	if err != nil {
		return err
	}
	got := storeHash(data)
	if undo && got == c.New {
		return nil
	}
	if got != c.Old {
		return fmt.Errorf("%s changed during skills transaction; inspect before retrying", c.Path)
	}
	if c.New == "" {
		err = dir.Remove(base)
	} else {
		staged, e := readStoreFile(dir, next, 2*MaxBytes)
		if e != nil {
			return e
		}
		if storeHash(staged) != c.New {
			return fmt.Errorf("damaged staging file for %s", c.Path)
		}
		err = dir.Rename(next, base)
	}
	if err != nil {
		return err
	}
	return syncStore(dir)
}

// A completed journal is only a cleanup list. Never roll back after this
// rename, even if the process dies while deleting its temporary files.
func (j *storeJournal) finish(root *os.Root) error {
	if err := root.Rename(journalName, cleanupName); err != nil {
		return err
	}
	if err := syncStore(root); err != nil {
		return err
	}
	return j.cleanup(root)
}

func (j *storeJournal) cleanup(root *os.Root) error {
	dirs := map[string]bool{}
	for i, c := range j.Changes {
		if ValidPath(c.Path) {
			for d := path.Dir(c.Path); d != "."; d = path.Dir(d) {
				dirs[d] = true
			}
		}
		dir, err := storeParent(root, c.Path, storeExisting)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		old, next := j.files(i)
		removed := false
		for _, file := range []string{old, next} {
			if err = dir.Remove(file); err == nil {
				removed = true
			} else if !errors.Is(err, fs.ErrNotExist) {
				dir.Close()
				return err
			}
		}
		if removed {
			err = syncStore(dir)
		}
		dir.Close()
		if removed && err != nil {
			return err
		}
	}
	// Prune only empty directories. Personal files and unrelated skills are
	// never recursively removed.
	for _, d := range slices.Backward(slices.Sorted(maps.Keys(dirs))) {
		if err := pruneStore(root, d); err != nil {
			return err
		}
	}
	if err := root.Remove(cleanupName); err != nil {
		return err
	}
	return syncStore(root)
}

func pruneStore(root *os.Root, d string) error {
	parent, err := storeParent(root, d, storeExisting)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer parent.Close()
	base := path.Base(d)
	dir, err := storeDir(parent, base, storeExisting)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	f, err := dir.Open(".")
	dir.Close()
	if err != nil {
		return err
	}
	_, err = f.Readdirnames(1)
	f.Close()
	if err == io.EOF {
		if err = parent.Remove(base); err == nil {
			err = syncStore(parent)
		}
	}
	return err
}

func recoverStore(root *os.Root) error {
	j, err := readJournal(root, journalName)
	if err != nil {
		return err
	}
	done, err := readJournal(root, cleanupName)
	if err != nil {
		return err
	}
	if done != nil {
		if j != nil {
			return errors.New("conflicting skills transaction journals")
		}
		return done.cleanup(root)
	}
	if j == nil {
		return nil
	}
	var errs []error
	for i := range slices.Backward(j.Changes) {
		if err := j.move(root, i, true); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("restore skills from %s: %w", journalName, errors.Join(errs...))
	}
	return j.finish(root)
}

func commitStore(ctx context.Context, root *os.Root, changes []storeChange, before, after map[string][]byte, hook func(string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	j := storeJournal{ID: storeHash([]byte(rand.Text())), Changes: changes}
	j.Checksum = j.sum()
	tmp := ".hf-" + j.ID + ".pending"
	if err := writeStoreFile(root, tmp, storeJSON(j), 0600); err != nil {
		if !errors.Is(err, fs.ErrExist) {
			root.Remove(tmp)
		}
		return err
	}
	if err := root.Rename(tmp, journalName); err != nil {
		root.Remove(tmp)
		return err
	}
	// No business file is changed until every backup and replacement has
	// been synced on its own filesystem. Undo uses renames, not fresh copies.
	run := func() error {
		if err := syncStore(root); err != nil {
			return err
		}
		for i, c := range changes {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := j.stage(root, i, before[c.Path], after[c.Path]); err != nil {
				return err
			}
		}
		for i, c := range changes {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := j.move(root, i, false); err != nil {
				return err
			}
			if hook != nil {
				if err := hook(c.Path); err != nil {
					return err
				}
			}
		}
		var check storeView
		if err := check.read(root); err != nil {
			return err
		}
		if !maps.EqualFunc(check.raw, after, bytes.Equal) {
			return errors.New("installed skills verification failed")
		}
		return ctx.Err()
	}
	if err := run(); err != nil {
		return errors.Join(err, recoverStore(root))
	}
	if err := j.finish(root); err != nil {
		return errors.Join(err, recoverStore(root))
	}
	return nil
}
