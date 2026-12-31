package modelcache

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/hyperf/hf/database"
)

func TestCacheKeyIndexMigration(t *testing.T) {
	// Applied histories include the original DDL in their checksum.
	for _, tc := range []struct {
		dialect        database.Dialect
		digest, schema string
	}{
		{database.MySQL, "909e1a387b476fa8cf514703f176bc09922fae726d2ee96da0a3c64081f9d95f", ""},
		{database.PostgreSQL, "3cfa6c6bd2a2f4e2cc5e22d2010b5f4eadbcd018ebc59908b1080cc53c012e54", "Tenant"},
	} {
		q, err := NewInvalidationsFor(tc.dialect, new(sql.DB), "order", func(context.Context, string) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		base := q.Migration(1)
		if base.Version != 1 || base.Down != "" || fmt.Sprintf("%x", sha256.Sum256([]byte(base.Up))) != tc.digest {
			t.Fatal("original migration changed", tc.dialect)
		}
		index, err := q.CacheKeyIndexMigration(2, tc.schema)
		if err != nil || index.Version != 2 {
			t.Fatal(index, err)
		}
		if tc.dialect == database.MySQL {
			if index.Up != "CREATE INDEX hf_cache_key ON `order` (cache_key)" || index.Down != "DROP INDEX hf_cache_key ON `order`" {
				t.Fatal(index)
			}
			if got, err := q.CacheKeyIndexMigration(2, "other"); err == nil || got != (database.Migration{}) {
				t.Fatal("accepted a schema on MySQL")
			}
			continue
		}
		for _, bad := range []string{"", "a.b", `trust"me`, "schema;SELECT", strings.Repeat("s", 64)} {
			if got, err := q.CacheKeyIndexMigration(2, bad); err == nil || got != (database.Migration{}) {
				t.Fatal("accepted schema", bad)
			}
		}
		name := strings.TrimPrefix(index.Down, `DROP INDEX "Tenant".`)
		if !strings.HasPrefix(name, `"hf_cache_key_`) || index.Up != `CREATE INDEX `+name+` ON "Tenant"."order" (cache_key)` {
			t.Fatal(index)
		}
	}
}

func TestCacheKeyIndexNames(t *testing.T) {
	names := map[string]bool{}
	for _, suffix := range []string{"x", "X", "y"} {
		table := strings.Repeat("t", 62) + suffix
		q, err := NewInvalidationsFor(database.PostgreSQL, new(sql.DB), table, func(context.Context, string) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		idx, err := q.CacheKeyIndexMigration(2, "public")
		if err != nil {
			t.Fatal(err)
		}
		again, err := q.CacheKeyIndexMigration(2, "public")
		name := strings.Trim(strings.TrimPrefix(idx.Down, `DROP INDEX "public".`), `"`)
		if err != nil || idx != again || len(name) > 63 || !tableName.MatchString(name) || names[name] {
			t.Fatal("unstable, truncated or conflicting index", idx, err)
		}
		names[name] = true
	}
}
