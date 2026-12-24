package catalog_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/starter/catalog"
	"github.com/huangdijia/hyperf-go/src/telemetry"
)

type stubStore struct {
	key string
	ttl time.Duration
	raw []byte
	err error
}

func (s *stubStore) Remember(_ context.Context, key string, ttl time.Duration, _ func(context.Context) ([]byte, error)) ([]byte, error) {
	s.key, s.ttl = key, ttl
	return s.raw, s.err
}

// A closed pool makes SQL fallthrough observable without a network connection.
func offline(t *testing.T, store catalog.Store, rec *telemetry.Recorder) *catalog.Catalog {
	t.Helper()
	db, err := sql.Open("mysql", "unused@tcp(127.0.0.1:13306)/unused")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	c, err := catalog.New(db, store, rec)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestM16CatalogValidation(t *testing.T) {
	if _, err := catalog.New(nil, nil, nil); err == nil {
		t.Fatal("accepted a nil database")
	}
	r := telemetry.NewRecorder()
	c := offline(t, &stubStore{}, r)
	ctx := t.Context()
	for _, id := range []string{"", "0", "-1", "+1", "01", " 1", "1.0", "1e2", "２", "18446744073709551616"} {
		if ok, err := c.Put(ctx, catalog.Item{ID: id, Name: "valid"}); ok || !errors.Is(err, catalog.ErrInvalid) {
			t.Fatalf("accepted invalid id %q for write", id)
		}
		if _, err := c.Find(ctx, id); !errors.Is(err, catalog.ErrInvalid) {
			t.Fatalf("accepted invalid id %q for read", id)
		}
	}
	for _, name := range []string{"", "\t\u3000", "\xff", strings.Repeat("茶", 129)} {
		if ok, err := c.Put(ctx, catalog.Item{ID: "1", Name: name}); ok || !errors.Is(err, catalog.ErrInvalid) {
			t.Fatal("accepted invalid name")
		}
	}
	if r.Snapshot().Calls != 0 {
		t.Fatal("validation should precede all I/O")
	}
}

func TestM16CatalogCacheHit(t *testing.T) {
	item := catalog.Item{ID: "18446744073709551615", Name: strings.Repeat("🌱", 128)}
	raw, err := json.Marshal(item)
	if err != nil || !bytes.HasPrefix(raw, []byte(`{"id":"18446744073709551615","name":"`)) {
		t.Fatal("unexpected item encoding")
	}
	store := &stubStore{raw: raw}
	r := telemetry.NewRecorder()
	c := offline(t, store, r)
	got, err := c.Find(t.Context(), item.ID)
	if err != nil || got != item || store.key != "catalog:v1:"+item.ID || store.ttl != 5*time.Minute {
		t.Fatalf("cache hit failed: %v", err)
	}
	stats := r.Snapshot()
	if len(stats.Spans) != 1 || stats.Spans[0].Role != "redis" || stats.Spans[0].Outcome != "ok" {
		t.Fatal("expected one successful Redis span")
	}
	for _, raw := range []string{"{", "null", `{"id":"1","name":"other"}`, `{"id":"18446744073709551615","name":""}`,
		`{"id":"18446744073709551615","name":"` + "\xff" + `"}`} {
		store.raw = []byte(raw)
		if got, err := c.Find(t.Context(), item.ID); err == nil || got != (catalog.Item{}) {
			t.Fatal("accepted corrupt or unrelated cached row")
		}
	}
	store.err = errors.New("redis fixture unavailable")
	if _, err = c.Find(t.Context(), item.ID); !errors.Is(err, store.err) {
		t.Fatal("lost cache error")
	}
	stats = r.Snapshot()
	encoded, err := json.Marshal(stats)
	if err != nil || stats.Errors != stats.Calls-1 || bytes.Contains(encoded, []byte(item.Name)) ||
		bytes.Contains(encoded, []byte(item.ID)) || bytes.Contains(encoded, []byte(store.err.Error())) {
		t.Fatal("failed spans leak values or have incorrect outcomes")
	}
}

func TestM16CatalogSQLFailure(t *testing.T) {
	for _, store := range []catalog.Store{nil, (*stubStore)(nil)} {
		r := telemetry.NewRecorder()
		c := offline(t, store, r)
		ctx := t.Context()
		if err := c.Migrate(ctx); err == nil {
			t.Fatal("migration on closed pool")
		}
		if ok, err := c.Put(ctx, catalog.Item{ID: "1", Name: "茶"}); ok || err == nil || errors.Is(err, catalog.ErrConflict) {
			t.Fatal("unexpected write status after SQL failure")
		}
		if _, err := c.Find(ctx, "1"); err == nil || errors.Is(err, catalog.ErrNotFound) {
			t.Fatal("SQL failure misreported as missing row")
		}
		stats := r.Snapshot()
		if stats.Errors != 3 || len(stats.Spans) != 3 {
			t.Fatal("expected three failed SQL spans")
		}
		for _, span := range stats.Spans {
			if span.Role != "sql" {
				t.Fatal("nil cache should bypass Redis")
			}
		}
	}
}
