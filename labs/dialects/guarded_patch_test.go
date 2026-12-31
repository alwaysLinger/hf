package dialects

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/validation"
	"github.com/hyperf/hf/web"
)

func TestGuardedPatchSQLite(t *testing.T) {
	type profile struct {
		ID, Tenant, Version int
		Deleted             sql.NullInt64
		Enabled             bool
		Quota               int
		Remark              sql.NullString
	}
	repo, err := database.NewRepositoryFor(database.SQLite, database.Model[profile]{
		Table: "profiles", Key: "id", Columns: []string{"tenant", "version", "deleted_at", "enabled", "quota", "remark"},
		Values: func(p profile) []any { return []any{p.Tenant, p.Version, p.Deleted, p.Enabled, p.Quota, p.Remark} },
		Dest: func(p *profile) []any {
			return []any{&p.ID, &p.Tenant, &p.Version, &p.Deleted, &p.Enabled, &p.Quota, &p.Remark}
		},
	})
	check(t, err)
	const ddl = `CREATE TABLE profiles (id INTEGER PRIMARY KEY, tenant INTEGER, version INTEGER, deleted_at INTEGER, enabled BOOLEAN, quota INTEGER, remark TEXT);
		INSERT INTO profiles VALUES (1,7,3,NULL,1,10,'old'), (2,7,3,NULL,1,10,'old');`
	for _, tc := range []struct {
		name, intervening string
		wantWrites        int64
	}{
		{"success", "", 1},
		{"rollback", "", 1},
		{"tenant_changed", "UPDATE profiles SET tenant=8 WHERE id=1", 0},
		{"soft_deleted", "UPDATE profiles SET deleted_at=1 WHERE id=1", 0},
		{"stale_version", "UPDATE profiles SET version=4,quota=21 WHERE id=1", 0},
		{"primary_key_only_control", "UPDATE profiles SET tenant=8 WHERE id=1", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, peer := factorySQLite(t, ddl)
			req := httptest.NewRequestWithContext(ctx, "PATCH", "/profiles/1", strings.NewReader(`{"enabled":false,"quota":0,"remark":null}`))
			req.SetPathValue("id", "1")
			req.Header.Set("Content-Type", "application/json")
			input, err := web.Bind(req, 1024, validation.FormRequest[profilePatch]{Authorize: validation.Allow})
			check(t, err)
			changes, err := input.changes(true)
			check(t, err)
			snapshot, err := repo.Find(ctx, db, input.ID)
			check(t, err)
			where := database.Query{}.Where("tenant", "=", 7).Where("deleted_at", "=", nil).Where("version", "=", snapshot.Version)
			changes["version"] = snapshot.Version + 1

			// The other connection commits after the read but before the write.
			if tc.intervening != "" {
				_, err = peer.ExecContext(ctx, tc.intervening)
				check(t, err)
			}
			want, err := repo.Find(ctx, peer, input.ID)
			check(t, err)
			abort := errors.New("abort after registering notification")
			notified := 0
			out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
				var n int64
				var err error
				if tc.name == "primary_key_only_control" {
					n, err = repo.UpdateColumns(ctx, tx, input.ID, changes)
				} else {
					n, err = repo.UpdateColumnsWhere(ctx, tx, input.ID, where, changes)
				}
				if err != nil {
					return err
				}
				if n != tc.wantWrites {
					return fmt.Errorf("updated %d profiles, want %d", n, tc.wantWrites)
				}
				if n == 1 {
					tx.AfterCommit(func(context.Context) error { notified++; return nil })
				}
				if tc.name == "rollback" {
					return abort
				}
				return nil
			})
			wantNotifications := 0
			if tc.name == "rollback" {
				if out.State != transaction.RolledBack || !errors.Is(out.Err, abort) {
					t.Fatal(out)
				}
			} else {
				if out.State != transaction.Committed || out.Err != nil {
					t.Fatal(out)
				}
				if tc.wantWrites == 1 {
					want.Enabled, want.Quota, want.Remark, want.Version = false, 0, sql.NullString{}, 4
					wantNotifications = 1
				}
			}
			got, err := repo.Find(ctx, peer, input.ID)
			check(t, err)
			if got != want || notified != wantNotifications {
				t.Fatalf("profile %+v, notifications %d, want %+v and %d", got, notified, want, wantNotifications)
			}
		})
	}

	t.Run("same_version", func(t *testing.T) {
		// Allow sqlite3's default five-second busy timeout for the second writer.
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		db, peer := factorySQLite(t, ddl)
		db.SetMaxOpenConns(3) // one pinned observer and two simultaneous transactions
		where := database.Query{}.Where("tenant", "=", 7).Where("deleted_at", "=", nil).Where("version", "=", 3)
		notified := make(chan int, 2)
		ready := make(chan struct{}, 2)
		start := make(chan struct{})
		done := make(chan transaction.Outcome, 2)
		for _, quota := range []int{20, 30} {
			go func() {
				done <- transaction.Within(ctx, db, func(tx *transaction.Scope) error {
					// Hold distinct connections before either writer acquires a lock.
					ready <- struct{}{}
					select {
					case <-start:
					case <-ctx.Done():
						return ctx.Err()
					}
					n, err := repo.UpdateColumnsWhere(ctx, tx, 1, where, map[string]any{"quota": quota, "version": 4})
					if err != nil {
						return err
					}
					if n == 1 {
						tx.AfterCommit(func(context.Context) error { notified <- quota; return nil })
					} else if n != 0 {
						return fmt.Errorf("updated %d profiles", n)
					}
					return nil
				})
			}()
		}
		for range 2 {
			select {
			case <-ready:
			case <-ctx.Done():
			}
		}
		close(start)
		for range 2 {
			if out := <-done; out.State != transaction.Committed || out.Err != nil {
				t.Error(out)
			}
		}
		got, err := repo.Find(ctx, peer, 1)
		check(t, err)
		if len(notified) != 1 {
			t.Fatalf("expected one notification, got %d", len(notified))
		}
		if quota := <-notified; got.Version != 4 || got.Quota != quota {
			t.Fatalf("winning profile %+v, notified quota %d", got, quota)
		}
	})
}
