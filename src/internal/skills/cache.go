package skills

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/mod/semver"
)

var cacheHash = regexp.MustCompile("^[0-9a-f]{64}$")

// Index records are append-only and scoped to a single signing key. Never
// select an older cached index just because a release exists in that one.
func LatestCache(dir, version string) (Floor, string, error) {
	var floor Floor
	root, err := openStore(dir, storeExisting)
	if errors.Is(err, os.ErrNotExist) {
		return floor, "", nil
	}
	if err != nil {
		return floor, "", err
	}
	defer root.Close()
	listing, err := root.Open(".")
	if err != nil {
		return floor, "", err
	}
	defer listing.Close()
	entries, err := listing.ReadDir(-1)
	if err != nil {
		return floor, "", err
	}
	for _, e := range entries {
		seq, ok := strings.CutPrefix(e.Name(), "index-")
		if !ok {
			continue
		}
		n, err := strconv.ParseUint(seq, 10, 64)
		if err != nil || n == 0 || fmt.Sprint(n) != seq {
			return floor, "", errors.New("invalid skills cache sequence")
		}
		if n > floor.Sequence {
			floor.Sequence = n
		}
	}
	if floor.Sequence == 0 {
		return floor, "", nil
	}
	data, err := readStoreFile(root, fmt.Sprintf("index-%d", floor.Sequence), 64)
	if err != nil || !cacheHash.Match(data) {
		return floor, "", errors.New("invalid skills cache hash")
	}
	floor.Hash = string(data)
	var candidate, selected string
	for _, e := range entries {
		v, ok := strings.CutPrefix(e.Name(), floor.Hash+"-")
		if !ok || !ValidVersion(v) || version != "" && v != version || semver.Compare("v"+v, "v"+selected) <= 0 {
			continue
		}
		selected, candidate = v, filepath.Join(dir, e.Name())
	}
	return floor, candidate, nil
}

// Publish a complete object without clobbering an index selected by another process.
func addCacheFile(dir, name string, data []byte) error {
	root, err := openStore(dir, storeCreate)
	if err != nil {
		return err
	}
	defer root.Close()
	lock, err := lockStore(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	if prior, err := readStoreFile(root, name, MaxOffline); err != nil {
		return err
	} else if prior != nil {
		if bytes.Equal(prior, data) {
			return nil
		}
		return errors.New("conflicting or damaged skills cache entry")
	}
	tmp := ".tmp-" + rand.Text()
	if err := writeStoreFile(root, tmp, data, 0600); err != nil {
		if !errors.Is(err, os.ErrExist) {
			root.Remove(tmp)
		}
		return err
	}
	defer root.Remove(tmp)
	if err = root.Rename(tmp, name); err != nil {
		return err
	}
	return syncStore(root)
}

func RememberIndex(dir string, next Floor) error {
	old, _, err := LatestCache(dir, "")
	if err != nil {
		return err
	}
	if next.Sequence == 0 || !cacheHash.MatchString(next.Hash) || next.Sequence < old.Sequence ||
		next.Sequence == old.Sequence && next.Hash != old.Hash {
		return ErrReplay
	}
	if next != old {
		if err = addCacheFile(dir, fmt.Sprintf("index-%d", next.Sequence), []byte(next.Hash)); err != nil {
			return err
		}
	}
	current, _, err := LatestCache(dir, "")
	if err != nil {
		return err
	}
	if current != next {
		return ErrReplay
	}
	return nil
}

func SaveCache(dir string, s Selection, data []byte) error {
	if !cacheHash.MatchString(s.Hash) || !ValidVersion(s.Version) || len(data) == 0 || len(data) > MaxOffline {
		return errors.New("invalid skills cache entry")
	}
	if err := addCacheFile(dir, s.Hash+"-"+s.Version, data); err != nil {
		return err
	}
	return RememberIndex(dir, s.Floor)
}
