package engine

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"example.org/hgc/domain"
	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
)

//go:embed schema.sql
var schema string

type Store struct {
	DB    *sql.DB
	NS    string
	Cache *redis.Client
}

func (s *Store) Migrate(ctx context.Context) error {
	for _, q := range strings.Split(schema, ";") {
		if strings.TrimSpace(q) != "" {
			if _, e := s.DB.ExecContext(ctx, q); e != nil {
				return e
			}
		}
	}
	return nil
}
func legacyKey(k string) bool {
	return strings.Trim(k, " \t\n\r\x00\x0b") != "" && len(k) <= 128 && utf8.ValidString(k)
}
func key(k string) bool        { return legacyKey(k) && strings.TrimSpace(k) != "" }
func validTitle(t string) bool { return strings.TrimSpace(t) != "" && utf8.RuneCountInString(t) <= 200 }
func cacheKey(ns, t, id string, v int64) string {
	enc := func(k string) string { return base64.RawURLEncoding.EncodeToString([]byte(k)) }
	return fmt.Sprintf("hgc:%s:%s:%s:%d", ns, enc(t), enc(id), v)
}
func normalize(e error) error {
	if errors.Is(e, sql.ErrNoRows) {
		return domain.ErrMissing
	}
	var me *mysql.MySQLError
	if errors.As(e, &me) && me.Number == 1062 {
		return domain.ErrConflict
	}
	return e
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Store) read(ctx context.Context, q queryer, t, id string, lock bool) (domain.Lead, error) {
	stmt := "SELECT title,state,revision FROM hgc_leads WHERE ns=? AND tenant=? AND lead_id=?"
	if lock {
		stmt += " FOR UPDATE"
	}
	l := domain.Lead{Tenant: t, ID: id}
	err := q.QueryRowContext(ctx, stmt, s.NS, t, id).Scan(&l.Title, &l.State, &l.Version)
	return l, normalize(err)
}

// A version read from the primary is the freshness fence. This is a payload cache.
func (s *Store) Get(ctx context.Context, t, id string) (domain.Lead, string, error) {
	var l domain.Lead
	if !legacyKey(t) || !legacyKey(id) {
		return l, "", domain.ErrInvalid
	}
	var v int64
	if err := s.DB.QueryRowContext(ctx, "SELECT revision FROM hgc_leads WHERE ns=? AND tenant=? AND lead_id=? AND state <> 'deleted'", s.NS, t, id).Scan(&v); err != nil {
		return l, "", normalize(err)
	}
	status := "bypass"
	if s.Cache != nil {
		buf, err := s.Cache.Get(ctx, cacheKey(s.NS, t, id, v)).Bytes()
		if err == nil && json.Unmarshal(buf, &l) == nil && l.Version == v && l.Tenant == t && l.ID == id && l.State != "deleted" {
			return l, "hit", nil
		}
		if err == nil || errors.Is(err, redis.Nil) {
			status = "miss"
		}
	}
	l, err := s.read(ctx, s.DB, t, id, false)
	if err != nil {
		return l, status, err
	}
	if l.State == "deleted" {
		return l, status, domain.ErrMissing
	}
	if s.Cache != nil && status == "miss" {
		b, _ := json.Marshal(l)
		if s.Cache.Set(ctx, cacheKey(s.NS, t, id, l.Version), b, time.Minute).Err() != nil {
			status = "bypass"
		}
	}
	return l, status, nil
}
func (s *Store) insert(ctx context.Context, tx *sql.Tx, l domain.Lead) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO hgc_leads(ns,tenant,lead_id,title,state,revision) VALUES(?,?,?,?,?,?)", s.NS, l.Tenant, l.ID, l.Title, l.State, l.Version)
	return normalize(err)
}
func (s *Store) enqueue(ctx context.Context, tx *sql.Tx, l domain.Lead, op string) (int64, error) {
	r, err := tx.ExecContext(ctx, "INSERT INTO hgc_events(ns,tenant,lead_id,revision,operation,state) VALUES(?,?,?,?,?,?)", s.NS, l.Tenant, l.ID, l.Version, op, l.State)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}
func (s *Store) Create(ctx context.Context, in domain.Input, legacy, fail bool) (domain.Lead, bool, error) {
	l := domain.Lead{Tenant: in.Tenant, ID: in.ID, Title: in.Title, State: "active", Version: 1}
	if !legacyKey(in.Tenant) || !legacyKey(in.ID) || (!legacy && (!key(in.Tenant) || !key(in.ID) || !validTitle(in.Title))) {
		return l, false, domain.ErrInvalid
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return l, false, err
	}
	defer tx.Rollback()
	if err = s.insert(ctx, tx, l); err != nil {
		if legacy && errors.Is(err, domain.ErrConflict) {
			return l, false, nil
		}
		return l, false, err
	}
	if fail {
		l.Version = 0
	} // Only the isolated legacy fixture can request a failed second write.
	if _, err = s.enqueue(ctx, tx, l, "create"); err != nil {
		return l, false, err
	}
	if err = tx.Commit(); err != nil {
		return l, false, err
	}
	return l, true, nil
}
func (s *Store) Change(ctx context.Context, op string, in domain.Input, rule domain.Rule) (domain.Lead, error) {
	var l domain.Lead
	if !legacyKey(in.Tenant) || !legacyKey(in.ID) || in.Version <= 0 {
		return l, domain.ErrInvalid
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return l, err
	}
	defer tx.Rollback()
	l, err = s.read(ctx, tx, in.Tenant, in.ID, true)
	if err != nil {
		return l, err
	}
	if l.State == "deleted" {
		return l, domain.ErrMissing
	}
	if l.Version != in.Version {
		return l, domain.ErrConflict
	}
	switch op {
	case "update":
		if !validTitle(in.Title) {
			return l, domain.ErrInvalid
		}
		l.Title = in.Title
	case "delete":
		l.State = "deleted"
	default:
		if rule == nil {
			return l, domain.ErrInvalid
		}
		state, e := rule(l, in)
		if e != nil {
			return l, e
		}
		if !nameOK.MatchString(state) || state == "deleted" {
			return l, domain.ErrInvalid
		}
		l.State = state
	}
	l.Version++
	_, err = tx.ExecContext(ctx, "UPDATE hgc_leads SET title=?,state=?,revision=? WHERE ns=? AND tenant=? AND lead_id=?", l.Title, l.State, l.Version, s.NS, l.Tenant, l.ID)
	if err != nil {
		return l, err
	}
	if _, err = s.enqueue(ctx, tx, l, op); err != nil {
		return l, err
	}
	return l, tx.Commit()
}
