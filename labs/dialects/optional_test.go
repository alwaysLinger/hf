package dialects

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/hftest/fake"
	"github.com/hyperf/hf/validation"
	"github.com/hyperf/hf/web"
)

type profilePatch struct {
	ID      int                   `bind:"path,id" json:"id"`
	Enabled web.Optional[bool]    `bind:"json,enabled,optional" json:"enabled"`
	Quota   web.Optional[int]     `bind:"json,quota,optional" json:"quota"`
	Remark  web.Optional[*string] `bind:"json,remark,optional" json:"remark"`
}

func (p profilePatch) changes(mayClear bool) (map[string]any, error) {
	m := make(map[string]any)
	if v, ok := p.Enabled.Get(); ok {
		m["enabled"] = v
	}
	if v, ok := p.Quota.Get(); ok {
		m["quota"] = v
	}
	if v, ok := p.Remark.Get(); ok {
		if v == nil && !mayClear {
			return nil, validation.ErrUnauthorized
		}
		m["remark"] = v
	}
	return m, nil
}

func TestOptionalPatchSQLite(t *testing.T) {
	type profile struct {
		ID      int
		Enabled bool
		Quota   int
		Remark  sql.NullString
	}
	repo, err := database.NewRepositoryFor(database.SQLite, database.Model[profile]{
		Table: "profiles", Key: "id", Columns: []string{"enabled", "quota", "remark"},
		Values: func(v profile) []any { return []any{v.Enabled, v.Quota, v.Remark} },
		Dest:   func(v *profile) []any { return []any{&v.ID, &v.Enabled, &v.Quota, &v.Remark} },
	})
	check(t, err)
	const limit = 2048
	const zeros = `{"enabled":false,"quota":0}`
	note := strings.Repeat("好", 500)
	initial := profile{1, true, 10, sql.NullString{String: "old", Valid: true}}
	zeroed := profile{1, false, 0, initial.Remark}
	for _, tc := range []struct {
		name, body                        string
		status                            int
		target, media                     string
		field, code                       string
		deny, mayClear, cancel, dropFalse bool
		columns                           string
		want                              profile
	}{
		{name: "empty", body: `{}`, status: 200},
		{name: "zeros", body: zeros, status: 200, columns: "enabled,quota", want: zeroed},
		{name: "same_value", body: `{"quota":10}`, status: 200, columns: "quota", want: initial},
		{name: "clear", body: `{"remark":null}`, mayClear: true, status: 200, columns: "remark", want: profile{1, true, 10, sql.NullString{}}},
		{name: "empty_string", body: `{"remark":""}`, status: 200, columns: "remark", want: profile{1, true, 10, sql.NullString{Valid: true}}},
		{name: "max_length", body: `{"remark":"` + note + `"}`, status: 200, columns: "remark", want: profile{1, true, 10, sql.NullString{String: note, Valid: true}}},
		{name: "no_clear_permission", body: `{"quota":2,"remark":null}`, status: 403},
		{name: "unauthorized", body: zeros, deny: true, status: 403},
		{name: "unauthorized_empty", body: `{}`, deny: true, status: 403},
		{name: "other_tenant", target: "/profiles/2", body: zeros, status: 404},
		{name: "other_tenant_empty", target: "/profiles/2", body: `{}`, status: 404},
		{name: "soft_deleted", target: "/profiles/3", body: zeros, status: 404},
		{name: "null_scalar", body: `{"enabled":null}`, status: 400},
		{name: "wrong_type", body: `{"quota":"0"}`, status: 400},
		{name: "overflow", body: `{"quota":9223372036854775808}`, status: 400},
		{name: "duplicate", body: `{"quota":2,"quota":0}`, status: 400},
		{name: "case", body: `{"Quota":0}`, status: 400},
		{name: "unknown", body: `{"quota":0,"tenant":42}`, status: 400},
		{name: "trailing", body: zeros + " {}", status: 400},
		{name: "cancel", body: zeros, cancel: true, status: 408},
		{name: "body_limit", body: zeros + strings.Repeat(" ", limit), status: 413},
		{name: "query_limit", body: zeros, target: "/profiles/1?" + strings.Repeat("a", limit+1), status: 414},
		{name: "media", body: zeros, media: "text/plain", status: 415},
		{name: "too_long", body: `{"quota":0,"remark":"` + note + `好"}`, status: 422, field: "remark", code: "length"},
		{name: "required_if", body: `{"enabled":false}`, status: 422, field: "quota", code: "required_if"},
		// Negative control: the same successful HTTP response and event count
		// must not hide the lost false in the stored row or SET list.
		{name: "lost_false", body: zeros, dropFalse: true, status: 200, columns: "enabled,quota", want: zeroed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			// UPDATE OF observes the actual SET list even for equal values.
			db, peer := factorySQLite(t, `
				CREATE TABLE profiles(id INTEGER PRIMARY KEY, tenant INTEGER, deleted_at INTEGER, enabled BOOLEAN, quota INTEGER, remark TEXT);
				INSERT INTO profiles VALUES (1,7,NULL,1,10,'old'), (2,8,NULL,1,10,'old'), (3,7,1,1,10,'old');
				CREATE TABLE changes(col TEXT);
				CREATE TRIGGER flag AFTER UPDATE OF enabled ON profiles BEGIN INSERT INTO changes VALUES ('enabled'); END;
				CREATE TRIGGER amount AFTER UPDATE OF quota ON profiles BEGIN INSERT INTO changes VALUES ('quota'); END;
				CREATE TRIGGER note AFTER UPDATE OF remark ON profiles BEGIN INSERT INTO changes VALUES ('remark'); END;
				CREATE TRIGGER protected BEFORE UPDATE OF id,tenant,deleted_at ON profiles BEGIN SELECT RAISE(ABORT,'protected'); END;`)
			const updated = "profile.updated"
			events, err := fake.NewEvents(updated)
			check(t, err)
			// At dispatch, the independent connection must already see the write.
			check(t, events.Bus().On(updated, 1, func(ctx context.Context, _ any) error {
				var column string
				return peer.QueryRowContext(ctx, "SELECT col FROM changes LIMIT 1").Scan(&column)
			}))
			form := validation.FormRequest[profilePatch]{
				Authorize: func(context.Context) (bool, error) { return !tc.deny, nil },
				Fields: []validation.Field{
					{Path: "quota", Rules: []validation.Rule{validation.RequiredIf("enabled", false)}},
					{Path: "remark", Nullable: true, Rules: []validation.Rule{validation.String(), validation.Length(0, 500)}},
				},
			}
			route := web.Route{Method: "PATCH", Pattern: "/profiles/{id}", Handle: func(r *http.Request) (web.Response, error) {
				p, err := web.Bind(r, limit, form)
				if err != nil {
					if !reflect.DeepEqual(p, profilePatch{}) {
						t.Error("Bind exposed partial input")
					}
					return web.Response{}, err
				}
				changes, err := p.changes(tc.mayClear)
				if err != nil {
					return web.Response{}, err
				}
				if tc.dropFalse && changes["enabled"] == false {
					delete(changes, "enabled")
				}
				ctx := r.Context()
				out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
					// UpdateColumns filters by primary key only. Scope the lookup
					// and write together in this SQLite transaction.
					var id int
					err := tx.QueryRowContext(ctx, "SELECT id FROM profiles WHERE id=? AND tenant=7 AND deleted_at IS NULL", p.ID).Scan(&id)
					if errors.Is(err, sql.ErrNoRows) {
						return &web.HTTPError{Status: 404}
					}
					if err != nil {
						return err
					}
					if len(changes) == 0 {
						return nil
					}
					n, err := repo.UpdateColumns(ctx, tx, id, changes)
					if err != nil {
						return err
					}
					if n != 1 {
						return fmt.Errorf("updated %d profiles", n)
					}
					tx.AfterCommit(func(ctx context.Context) error {
						return events.Bus().Dispatch(ctx, updated, id)
					})
					return nil
				})
				return web.Text(200, "ok"), out.Err
			}}
			app, err := web.New(events.Bus(), []web.Route{route}, nil, web.JSONExceptions(nil))
			check(t, err)
			req := httptest.NewRequestWithContext(ctx, "PATCH", cmp.Or(tc.target, "/profiles/1"), strings.NewReader(tc.body))
			req.Header.Set("Content-Type", cmp.Or(tc.media, "application/json"))
			if tc.cancel {
				stopped, cancel := context.WithCancel(ctx)
				cancel()
				req = req.WithContext(stopped)
			}
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Errorf("HTTP %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			if tc.status >= 400 {
				var problem web.Problem
				if json.Unmarshal(rec.Body.Bytes(), &problem) != nil || problem.Status != tc.status {
					t.Errorf("problem: %s", rec.Body.String())
				}
				if tc.status == 422 && !reflect.DeepEqual(problem.Errors, map[string][]string{tc.field: {tc.code}}) {
					t.Errorf("field errors: %v", problem.Errors)
				}
			}
			got, err := repo.Find(ctx, peer, 1)
			check(t, err)
			var protected int
			check(t, peer.QueryRowContext(ctx, `
				SELECT count(*) FROM profiles WHERE enabled=1 AND quota=10 AND remark='old'
				AND ((id=2 AND tenant=8 AND deleted_at IS NULL) OR (id=3 AND tenant=7 AND deleted_at=1))`).Scan(&protected))
			if protected != 2 {
				t.Fatal("other tenant or soft-deleted profile modified")
			}
			var columns string
			check(t, peer.QueryRowContext(ctx, "SELECT coalesce(group_concat(col), '') FROM (SELECT col FROM changes ORDER BY col)").Scan(&columns))
			count, ok := events.Count(updated)
			want, notifications := initial, 0
			if tc.columns != "" {
				want, notifications = tc.want, 1
			}
			if !ok || count != notifications {
				t.Fatalf("events=%d known=%t, want %d", count, ok, notifications)
			}
			matches := got == want && columns == tc.columns
			if matches == tc.dropFalse {
				t.Fatalf("row=%+v columns=%q, expected %+v %q, dropFalse=%t", got, columns, want, tc.columns, tc.dropFalse)
			}
			if tc.dropFalse && (got != (profile{1, true, 0, initial.Remark}) || columns != "quota") {
				t.Fatalf("unexpected negative control: row=%+v columns=%q", got, columns)
			}
		})
	}
}
