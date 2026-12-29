package skills

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCacheSequence(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "absent")
	floor, path, err := LatestCache(dir, "")
	if err != nil || floor.Sequence != 0 || path != "" {
		t.Fatal(floor, path, err)
	}
	if _, err = os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("read-only query wrote to disk")
	}
	early := Floor{1, strings.Repeat("a", 64)}
	newer := Floor{2, strings.Repeat("b", 64)}
	for _, v := range []string{"1.10.0", "1.2.0", "1.2.0"} {
		if err = SaveCache(dir, Selection{Floor: early, Release: Release{Version: v}}, []byte("signed")); err != nil {
			t.Fatal(err)
		}
	}
	f, p, err := LatestCache(dir, "")
	if err != nil || f != early || !strings.Contains(p, "1.10.0") {
		t.Fatal(f, p, err)
	}
	_, p, err = LatestCache(dir, "1.2.0")
	if err != nil || !strings.Contains(p, "1.2.0") {
		t.Fatal(p, err)
	}
	if err = RememberIndex(dir, Floor{1, newer.Hash}); !errors.Is(err, ErrReplay) {
		t.Fatal(err)
	}
	if err = RememberIndex(dir, newer); err != nil {
		t.Fatal(err)
	}
	f, p, err = LatestCache(dir, "")
	if err != nil || f != newer || p != "" {
		t.Fatal("old cache visible", f, p, err)
	}
	if err = RememberIndex(dir, early); !errors.Is(err, ErrReplay) {
		t.Fatal(err)
	}
}
