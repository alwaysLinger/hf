// Package products is the shop's small MySQL and Redis integration example.
// Schema changes are explicit CLI operations, never part of HTTP startup.
package products

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/huangdijia/hyperf-go/src/cache"
	"github.com/huangdijia/hyperf-go/src/data"
	"github.com/huangdijia/hyperf-go/src/database"
	"github.com/huangdijia/hyperf-go/src/logger"
	"github.com/huangdijia/hyperf-go/src/resource"
	"github.com/huangdijia/hyperf-go/src/serializer"
	"github.com/huangdijia/hyperf-go/src/session"
	"github.com/huangdijia/hyperf-go/src/stringable"
	"github.com/huangdijia/hyperf-go/src/validation"
	"github.com/huangdijia/hyperf-go/src/web"
)

type product struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

var productID = regexp.MustCompile("^[1-9][0-9]{0,8}$")

type Catalog struct {
	db       *database.Database
	repo     database.Repository[product]
	cache    *cache.Store
	sessions *session.Manager
}

func NewCatalog(pool *sql.DB, rc *redis.Client) (*Catalog, error) {
	db, err := database.New(pool)
	if err != nil {
		return nil, err
	}
	repo, err := database.NewRepository(database.Model[product]{
		Table: "shop_products", Key: "id", Columns: []string{"title"},
		Values: func(v product) []any { return []any{v.Title} },
		Dest:   func(v *product) []any { return []any{&v.ID, &v.Title} },
	})
	if err != nil {
		return nil, err
	}
	store, err := cache.New(rc, "shop_products")
	if err != nil {
		return nil, err
	}
	sessions, err := session.New(rc, session.Options{Namespace: "shop_products", Name: "__Host-shop", TTL: 15 * time.Minute})
	if err != nil {
		return nil, err
	}
	return &Catalog{db, repo, store, sessions}, nil
}

//hyperf:provide
func ProductErrors() (*web.ExceptionChain, error) {
	factory, err := logger.New(map[string]logger.Channel{"stderr": {Writer: os.Stderr}})
	if err != nil {
		return nil, err
	}
	log, err := factory.Get("products", "stderr")
	if err != nil {
		return nil, err
	}
	fallback := web.JSONExceptions(log)
	return &web.ExceptionChain{func(r *http.Request, e error) (web.Response, bool) {
		if !strings.HasPrefix(r.URL.Path, "/products/") {
			return web.Response{}, false
		}
		switch {
		case errors.Is(e, sql.ErrNoRows):
			e = &web.HTTPError{Status: 404}
		case errors.Is(e, session.ErrConflict):
			e = &web.HTTPError{Status: 409}
		case errors.Is(e, cache.ErrLost):
			e = &web.HTTPError{Status: 503}
		}
		return fallback(r, e)
	}}, nil
}

//hyperf:command products-migrate
func Migrate(ctx context.Context, args []string, c *Catalog) (string, error) {
	if len(args) != 0 {
		return "", errors.New("usage: products-migrate")
	}
	err := c.db.Migrate(ctx, "shop_product_migrations", []database.Migration{{
		Version: 1, Up: "CREATE TABLE shop_products (id INT UNSIGNED PRIMARY KEY, title VARCHAR(80) NOT NULL) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4",
		Down: "DROP TABLE shop_products",
	}})
	if err != nil {
		return "", err
	}
	return "ready", nil
}

//hyperf:command product-put
func Put(ctx context.Context, args []string, c *Catalog) (string, error) {
	if len(args) != 2 {
		return "", errors.New("usage: product-put ID TITLE")
	}
	p := product{args[0], stringable.Value(args[1]).Trim().String()}
	if err := validation.Validate(p,
		validation.Field{Path: "id", Rules: []validation.Rule{validation.Match(productID)}},
		validation.Field{Path: "title", Rules: []validation.Rule{validation.Required(), validation.Length(1, 80)}},
	); err != nil {
		return "", err
	}
	// This lease only reduces contention. Correctness still relies on the SQL
	// primary key and transaction. Never retry an ambiguous commit automatically.
	lease, err := c.cache.Acquire(ctx, p.ID, 10*time.Second)
	if err != nil {
		return "", err
	}
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = lease.Release(release)
	}()
	out := c.db.Within(ctx, func(tx *data.Scope) error {
		_, err := c.repo.Find(ctx, tx, p.ID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			err = c.repo.Insert(ctx, tx, p.ID, p)
		case err == nil:
			_, err = c.repo.Update(ctx, tx, p.ID, p)
		}
		if err != nil {
			return err
		}
		tx.AfterCommit(func(hook context.Context) error { return c.cache.Delete(hook, p.ID) })
		return nil
	})
	if out.Err != nil {
		return "", fmt.Errorf("product write (%s): %w", out.State, out.Err)
	}
	return p.ID, nil
}

//hyperf:route GET /products/{id}
func Show(r *http.Request, c *Catalog) (web.Response, error) {
	ctx, id := r.Context(), r.PathValue("id")
	if !productID.MatchString(id) {
		return web.Response{}, &web.HTTPError{Status: 422}
	}
	raw, err := c.cache.Remember(ctx, id, time.Minute, func(ctx context.Context) ([]byte, error) {
		row, err := c.repo.Find(ctx, c.db, id)
		if err != nil {
			return nil, err
		}
		return serializer.Encode(row)
	})
	if err != nil {
		return web.Response{}, err
	}
	p, err := serializer.Decode[product](raw)
	if err != nil || p.ID != id {
		return web.Response{}, errors.New("invalid product cache entry")
	}
	s, err := c.sessions.Load(r)
	if err != nil {
		return web.Response{}, err
	}
	visits := 1
	if last, ok := s.Get("visits"); ok {
		i, err := strconv.Atoi(last)
		if err != nil || i < 1 {
			return web.Response{}, errors.New("invalid visit counter")
		}
		visits = i + 1
	}
	s.Set("visits", strconv.Itoa(visits))
	body := resource.One(p, func(p product) map[string]string { return map[string]string{"id": p.ID, "title": p.Title} })
	body.Meta = map[string]any{"visits": visits}
	res, err := web.JSON(200, body)
	if err != nil {
		return web.Response{}, err
	}
	res.Headers.Set("Cache-Control", "private, no-store")
	if err = s.Commit(ctx, &res, session.Save); err != nil {
		return web.Response{}, err
	}
	return res, nil
}
