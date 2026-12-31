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
