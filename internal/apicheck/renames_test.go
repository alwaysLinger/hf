package main

import (
	"strings"
	"testing"
)

func TestHistoricalPackageMoves(t *testing.T) {
	before := &surface{modulePath: module, lines: []string{"viewengine\tfunc Blade(s string) error", "memory\ttype Local struct"}, contracts: map[string]string{
		"viewengine\tpackage name": "viewengine", "memory\tpackage name": "memory", "memory\tcomparable Local": "yes",
	}}
	after := &surface{modulePath: module, lines: []string{"view/blade\tfunc New(s string) error", "counter\ttype Local struct"}, contracts: map[string]string{
		"view/blade\tpackage name": "blade", "counter\tpackage name": "counter", "counter\tcomparable Local": "yes",
	}}
	if err := compatible(before, after); err == nil {
		t.Fatal("strict comparison accepted a removed package")
	}
	if err := migrateBaseline(before); err != nil {
		t.Fatal(err)
	}
	if err := compatible(before, after); err != nil {
		t.Fatal(err)
	}
	after.lines[0] = "view/blade\tfunc New(s []byte) error"
	delete(after.contracts, "counter\tcomparable Local")
	if err := compatible(before, after); err == nil || !strings.Contains(err.Error(), "func New(s string)") || !strings.Contains(err.Error(), "comparable Local") {
		t.Fatalf("missed signature or type contract change: %v", err)
	}
	after.contracts["memory\tpackage name"] = "memory"
	if err := migrateBaseline(after); err == nil {
		t.Fatal("merged two different baseline packages")
	}
}

func TestHistoricalTransactionSplit(t *testing.T) {
	original := &surface{modulePath: module, lines: []string{
		"data\ttype Record struct", "data\tfield Outcome.State State", "data\tfunc (*Scope).AfterCommit(f Hook)",
		"async\ttype Event struct", "orm\tfunc Update(tx *data.Scope) data.Outcome",
	}, contracts: map[string]string{
		"data\tpackage name": "data", "data\tcomparable Outcome": "yes", "async\tpackage name": "async",
	}}
	current := &surface{modulePath: module, lines: []string{
		"interop/orderstore\ttype Record struct", "database/transaction\tfield Outcome.State State",
		"database/transaction\tfunc (*Scope).AfterCommit(f Hook)", "interop/orderqueue\ttype Event struct",
		"orm\tfunc Update(tx *database/transaction.Scope) database/transaction.Outcome",
	}, contracts: map[string]string{
		"interop/orderstore\tpackage name": "orderstore", "database/transaction\tpackage name": "transaction",
		"database/transaction\tcomparable Outcome": "yes", "interop/orderqueue\tpackage name": "orderqueue",
	}}
	if err := migrateBaseline(original); err != nil {
		t.Fatal(err)
	}
	if err := compatible(original, current); err != nil {
		t.Fatal(err)
	}
	for i, line := range current.lines {
		current.lines[i] = ""
		if err := compatible(original, current); err == nil {
			t.Errorf("missed removal of %s", line)
		}
		current.lines[i] = line
	}
}

func TestHistoricalLocalCache(t *testing.T) {
	base := &surface{modulePath: module, lines: []string{
		"cache\tfunc NewLocal(n int) (*Local, error)", "cache\ttype Local struct",
		"cache\tfunc (*Local).Delete(key string)", "cache\ttype Store struct",
	}, contracts: map[string]string{"cache\tpackage name": "cache"}}
	if err := migrateBaseline(base); err != nil {
		t.Fatal(err)
	}
	current := &surface{modulePath: module, lines: []string{
		"cache/lru\tfunc New(n int) (*Cache, error)", "cache/lru\ttype Cache struct",
		"cache/lru\tfunc (*Cache).Delete(key string)", "cache\ttype Store struct",
	}, contracts: map[string]string{"cache\tpackage name": "cache", "cache/lru\tpackage name": "lru"}}
	if err := compatible(base, current); err != nil {
		t.Fatal(err)
	}
	current.lines[0] = "cache/lru\tfunc New() *Cache"
	if err := compatible(base, current); err == nil {
		t.Fatal("ignored changed constructor")
	}
}

func TestHistoricalModelCache(t *testing.T) {
	const hook = "\tfunc (*Model[T, K]).AfterCommit(ctx context.Context, _ orm.Event, v T) error"
	const forget = "\tfunc (*Model[T, K]).Forget(ctx context.Context, id K) error"
	const replay = "\tfunc (*Invalidations).Replay(ctx context.Context, limit int) (int, error)"
	for _, pkg := range []string{"modelcache", "orm/modelcache"} {
		t.Run(pkg, func(t *testing.T) {
			before := &surface{modulePath: module, lines: []string{pkg + hook, pkg + forget, pkg + replay},
				contracts: map[string]string{pkg + "\tpackage name": "modelcache"}}
			after := &surface{modulePath: module, lines: []string{"modelcache" + forget, "modelcache" + replay},
				contracts: map[string]string{"modelcache\tpackage name": "modelcache"}}
			if err := compatible(before, after); err == nil || !strings.Contains(err.Error(), pkg+hook) {
				t.Fatalf("strict comparison missed the removed hook: %v", err)
			}
			if err := migrateBaseline(before); err != nil {
				t.Fatal(err)
			}
			if err := compatible(before, after); err != nil {
				t.Fatal(err)
			}
			after.lines = nil
			delete(after.contracts, "modelcache\tpackage name")
			err := compatible(before, after)
			for _, want := range []string{forget, replay, "\tpackage name"} {
				if err == nil || !strings.Contains(err.Error(), "modelcache"+want) {
					t.Errorf("missed removal of %s: %v", want, err)
				}
			}
		})
	}

	if err := migrateBaseline(&surface{lines: []string{"modelcache" + hook}}); err == nil {
		t.Fatal("retired the hook without a matching Forget")
	}
	changed := "modelcache" + strings.Replace(hook, "orm.Event", "string", 1)
	before := &surface{modulePath: module, lines: []string{changed, "modelcache" + forget}}
	if err := migrateBaseline(before); err != nil {
		t.Fatal(err)
	}
	if err := compatible(before, &surface{modulePath: module, lines: []string{"modelcache" + forget}}); err == nil || !strings.Contains(err.Error(), changed) {
		t.Fatalf("ignored a different hook signature: %v", err)
	}
}
