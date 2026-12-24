package catalog_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/cache"
	"github.com/huangdijia/hyperf-go/src/data"
	"github.com/huangdijia/hyperf-go/src/starter/catalog"
	"github.com/huangdijia/hyperf-go/src/telemetry"
)

func TestM16CatalogLive(t *testing.T) {
	if os.Getenv("M16_CATALOG_LIVE") != "1" {
		t.Skip("requires the isolated MySQL and Redis fixtures")
	}
	t.Setenv("M3_DB_PORT", "13306")
	db, closeDB, err := data.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	rc, closeCache, err := data.Cache()
	if err != nil {
		t.Fatal(err)
	}
	defer closeCache()
	store, err := cache.New(rc, "m16_"+rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	origin, err := catalog.New(db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = origin.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// Exercise a primary key larger than the signed 64-bit maximum.
	var buf [8]byte
	rand.Read(buf[:])
	n := binary.BigEndian.Uint64(buf[:]) | (1 << 63)
	item := catalog.Item{ID: strconv.FormatUint(n, 10), Name: "测试🌱" + rand.Text()}
	key := "catalog:v1:" + item.ID
	reader, err := catalog.New(db, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Find(ctx, item.ID); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("missing row: %v", err)
	}
	if _, hit, err := store.Get(ctx, key); err != nil || hit {
		t.Fatalf("missing row was cached or Redis unavailable: %v", err)
	}

	type result struct {
		created bool
		err     error
	}
	const count = 8
	results := make(chan result, count)
	start := make(chan struct{})
	for range count {
		go func() {
			<-start
			created, err := origin.Put(ctx, item)
			results <- result{created, err}
		}()
	}
	close(start)
	created := 0
	for range count {
		r := <-results
		if r.err != nil {
			t.Errorf("parallel put: %v", r.err)
		}
		if r.created {
			created++
		}
	}
	if created != 0 {
		defer func() {
			clean, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer stop()
			if err := store.Delete(clean, key); err != nil {
				t.Error(err)
			}
			if _, err := db.ExecContext(clean, "DELETE FROM hf_catalog WHERE id=? AND name=?", n, item.Name); err != nil {
				t.Error(err)
			}
		}()
	}
	if created != 1 || t.Failed() {
		t.Fatalf("expected a single writer, got %d", created)
	}
	if ok, err := reader.Put(ctx, catalog.Item{ID: item.ID, Name: "other"}); ok || !errors.Is(err, catalog.ErrConflict) {
		t.Fatalf("expected conflict, got created=%t, err=%v", ok, err)
	}
	if got, err := origin.Find(ctx, item.ID); err != nil || got != item {
		t.Fatalf("SQL-only read failed: %v", err)
	}
	t.Log("one create, idempotent replays and conflict")

	rec := telemetry.NewRecorder()
	cached, err := catalog.New(db, store, rec)
	if err != nil {
		t.Fatal(err)
	}
	if _, hit, err := store.Get(ctx, key); err != nil || hit {
		t.Fatalf("expected a cold cache: %v", err)
	}
	for range 2 {
		if got, err := cached.Find(ctx, item.ID); err != nil || got != item {
			t.Fatalf("cached read failed: %v", err)
		}
		if _, hit, err := store.Get(ctx, key); err != nil || !hit {
			t.Fatalf("expected populated cache: %v", err)
		}
	}
	stats := rec.Snapshot()
	spans := stats.Spans
	if stats.Errors != 0 || len(spans) != 3 ||
		spans[0].Role != "sql" || spans[0].Method != "catalog.find" ||
		spans[1].Role != "redis" || spans[1].Method != "catalog.remember" ||
		spans[0].Parent != spans[1].Trace || spans[2].Role != "redis" || spans[2].Method != "catalog.remember" {
		t.Fatal("unexpected miss and hit spans")
	}
	encoded, err := json.Marshal(stats)
	if err != nil || bytes.Contains(encoded, []byte(item.ID)) || bytes.Contains(encoded, []byte(item.Name)) {
		t.Fatal("telemetry leaked item data or failed to encode")
	}
	t.Log("Redis miss -> SQL -> hit")
}
