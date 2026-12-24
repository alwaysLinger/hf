// Package catalog provides the starter's immutable MySQL product catalog.
package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-sql-driver/mysql"
	"github.com/huangdijia/hyperf-go/src/data"
	"github.com/huangdijia/hyperf-go/src/database"
	"github.com/huangdijia/hyperf-go/src/orm"
	"github.com/huangdijia/hyperf-go/src/telemetry"
)

var (
	ErrInvalid  = errors.New("catalog: invalid item or id")
	ErrConflict = errors.New("catalog: id already has a different name")
	ErrNotFound = errors.New("catalog: item not found")
)

// Item uses decimal strings so clients can represent all unsigned 64-bit IDs.
type Item struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Store is the subset of cache.Store required for read-through caching.
type Store interface {
	Remember(context.Context, string, time.Duration, func(context.Context) ([]byte, error)) ([]byte, error)
}

type row struct {
	id   uint64
	name string
}

type Catalog struct {
	db    *sql.DB
	model orm.Model[row, uint64]
	store Store
	rec   *telemetry.Recorder
}

// New borrows db and store. A nil store disables caching. No DDL is run here.
func New(db *sql.DB, store Store, rec *telemetry.Recorder) (*Catalog, error) {
	if db == nil {
		return nil, errors.New("catalog: missing MySQL pool")
	}
	if v := reflect.ValueOf(store); v.Kind() == reflect.Pointer && v.IsNil() {
		store = nil
	}
	repo, err := database.NewRepository(database.Model[row]{
		Table: "hf_catalog", Key: "id", Columns: []string{"name"},
		Values: func(v row) []any { return []any{v.name} },
		Dest:   func(v *row) []any { return []any{&v.id, &v.name} },
	})
	if err != nil {
		return nil, err
	}
	model, err := orm.New(repo, orm.Options[row, uint64]{Key: func(v row) uint64 { return v.id }})
	if err != nil {
		return nil, err
	}
	return &Catalog{db: db, model: model, store: store, rec: rec}, nil
}

// Migrate creates a missing table. It never rewrites an existing schema.
func (c *Catalog) Migrate(ctx context.Context) error {
	_, err := telemetry.Measure(ctx, c.rec, "sql", "catalog.migrate", func(ctx context.Context) (sql.Result, error) {
		return c.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS hf_catalog (
			id BIGINT UNSIGNED NOT NULL PRIMARY KEY,
			name VARCHAR(128) NOT NULL
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	})
	return err
}

func parseID(id string) (uint64, error) {
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != id {
		return 0, ErrInvalid
	}
	return n, nil
}

func validName(name string) bool {
	return utf8.ValidString(name) && utf8.RuneCountInString(name) <= 128 && strings.TrimSpace(name) != ""
}

// Put creates an item once. Identical replays return false, nil. An ambiguous
// commit is returned to the caller and is never automatically retried.
func (c *Catalog) Put(ctx context.Context, item Item) (bool, error) {
	id, err := parseID(item.ID)
	if err != nil || !validName(item.Name) {
		return false, ErrInvalid
	}
	return telemetry.Measure(ctx, c.rec, "sql", "catalog.put", func(ctx context.Context) (bool, error) {
		outcome := data.Within(ctx, c.db, func(s *data.Scope) error {
			return c.model.Create(ctx, s, row{id, item.Name})
		})
		if outcome.State == data.Committed {
			return true, outcome.Err
		}
		// Only a confirmed rollback after MySQL duplicate key permits a
		// replay check. Always compare with the authoritative row.
		var dup *mysql.MySQLError
		if outcome.State != data.RolledBack || !errors.As(outcome.Err, &dup) || dup.Number != 1062 {
			return false, outcome.Err
		}
		prev, err := c.model.Find(ctx, c.db, id)
		if err != nil {
			return false, err
		}
		if prev.name != item.Name {
			return false, ErrConflict
		}
		return false, nil
	})
}

func (c *Catalog) read(ctx context.Context, id uint64) (Item, error) {
	return telemetry.Measure(ctx, c.rec, "sql", "catalog.find", func(ctx context.Context) (Item, error) {
		v, err := c.model.Find(ctx, c.db, id)
		if errors.Is(err, sql.ErrNoRows) {
			return Item{}, ErrNotFound
		}
		if err != nil {
			return Item{}, err
		}
		if v.id != id || !validName(v.name) {
			return Item{}, errors.New("catalog: invalid database row")
		}
		return Item{strconv.FormatUint(v.id, 10), v.name}, nil
	})
}

// Find caches only successful reads. Use a deadline to bound waiting for a fill.
func (c *Catalog) Find(ctx context.Context, id string) (Item, error) {
	n, err := parseID(id)
	if err != nil {
		return Item{}, err
	}
	if c.store == nil {
		return c.read(ctx, n)
	}
	return telemetry.Measure(ctx, c.rec, "redis", "catalog.remember", func(ctx context.Context) (Item, error) {
		b, err := c.store.Remember(ctx, "catalog:v1:"+id, 5*time.Minute, func(ctx context.Context) ([]byte, error) {
			item, err := c.read(ctx, n)
			if err != nil {
				return nil, err
			}
			return json.Marshal(item)
		})
		if err != nil {
			return Item{}, err
		}
		var item Item
		if !utf8.Valid(b) || json.Unmarshal(b, &item) != nil || item.ID != id || !validName(item.Name) {
			return Item{}, errors.New("catalog: invalid cache entry")
		}
		return item, nil
	})
}
