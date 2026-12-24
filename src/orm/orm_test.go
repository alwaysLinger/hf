package orm_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/huangdijia/hyperf-go/src/database"
	"github.com/huangdijia/hyperf-go/src/orm"
)

func TestMappingAndJSON(t *testing.T) {
	repo, err := entries("entries")
	if err != nil {
		t.Fatal(err)
	}
	opt := options()
	opt.DeletedAt = "missing"
	if _, err = orm.New(repo, opt); err == nil {
		t.Fatal("missing tombstone column")
	}
	opt = options()
	opt.DeletedAt = "id"
	if repo.Source().PrimaryKey() != "id" {
		t.Fatal("unexpected key")
	}
	if _, err = orm.New(repo, opt); err == nil {
		t.Fatal("allowed primary key as tombstone")
	}
	opt = options()
	opt.Mark = nil
	if _, err = orm.New(repo, opt); err == nil {
		t.Fatal("partial tombstone setup")
	}
	plain, err := orm.New(repo, orm.Options[entry, int]{Key: entryID})
	if err != nil {
		t.Fatal(err)
	}
	if err = plain.Restore(t.Context(), nil, 1); err == nil {
		t.Fatal("restored without soft deletes")
	}
	if err = plain.Create(t.Context(), nil, entry{}); err == nil {
		t.Fatal("write without transaction")
	}

	var attr orm.JSON[[]int]
	if err = attr.Scan([]byte("[1,2]")); err != nil || !attr.Valid || !slices.Equal(attr.Data, []int{1, 2}) {
		t.Fatal(attr, err)
	}
	if v, e := attr.Value(); e != nil || v != "[1,2]" {
		t.Fatal(v, e)
	}
	for _, bad := range []any{"[1,", "[] []", 123} {
		if err = attr.Scan(bad); err == nil || attr.Valid || attr.Data != nil {
			t.Fatal("invalid cast", bad)
		}
	}
	if err = attr.Scan("null"); err != nil || !attr.Valid || attr.Data != nil {
		t.Fatal(attr, err)
	}
	if err = attr.Scan(nil); err != nil || attr.Valid {
		t.Fatal(attr, err)
	}
	if v, e := attr.Value(); e != nil || v != nil {
		t.Fatal(v, e)
	}
}

func TestRelations(t *testing.T) {
	ctx := t.Context()
	ids := []int{9, 1, 9, 12}
	loads := 0
	links := func(_ context.Context, keys []int) ([]entry, error) {
		loads++
		if !slices.Equal(keys, []int{9, 1, 12}) {
			t.Fatalf("keys %v", keys)
		}
		return []entry{{ID: 2, Parent: 9}, {ID: 1, Parent: 9}, {ID: 1, Parent: 1}, {ID: 3, Parent: 1}}, nil
	}
	targets := func(_ context.Context, keys []int) ([]entry, error) {
		loads++
		if !slices.Equal(keys, []int{2, 1, 3}) {
			t.Fatalf("keys %v", keys)
		}
		return []entry{{ID: 1}, {ID: 2}}, nil
	}
	tags, err := orm.ManyToMany(ctx, ids, links, func(v entry) (int, int) { return v.Parent, v.ID }, targets, entryID)
	if err != nil || loads != 2 || len(tags) != 3 || tags[12] == nil || len(tags[1]) != 1 || len(tags[9]) != 2 || tags[9][0].ID != 2 || tags[9][1].ID != 1 {
		t.Fatal(tags, loads, err)
	}
	if v, e := orm.HasMany(ctx, nil, links, parentID); e != nil || len(v) != 0 || loads != 2 {
		t.Fatal(v, e)
	}
	if v, e := orm.HasOne(ctx, ids, links, parentID); v != nil || !errors.Is(e, orm.ErrCardinality) {
		t.Fatal(v, e)
	}
	if v, e := orm.HasMany(ctx, ids, links, entryID); v != nil || e == nil {
		t.Fatal("unrelated targets")
	}
	stop := errors.New("load failed")
	broken := func(_ context.Context, _ []int) ([]entry, error) { return []entry{{ID: 9}}, stop }
	if v, e := orm.HasMany(ctx, ids, broken, entryID); v != nil || !errors.Is(e, stop) {
		t.Fatal(v, e)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := orm.HasOne(cancelled, ids, broken, entryID); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}

type pages struct{ n int }

func (p *pages) List(context.Context, database.Executor, database.Query) ([]entry, error) {
	p.n++
	if p.n == 1 {
		return make([]entry, 500), nil
	}
	return []entry{{ID: p.n}}, nil
}

func TestBatchWindows(t *testing.T) {
	p := new(pages)
	keys := make([]int, 501)
	for i := range keys {
		keys[i] = i
	}
	rows, err := orm.Batch[int](nil, p, "owner_id")(t.Context(), keys)
	if err != nil || p.n != 3 || len(rows) != 502 || rows[len(rows)-1].ID != 3 {
		t.Fatal(len(rows), p.n, err)
	}
}
