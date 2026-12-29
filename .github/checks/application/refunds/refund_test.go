// Copied only into a fresh minimal application with the database component.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"example.org/shop/modules/app"
	"example.org/shop/wired"
	"github.com/go-sql-driver/mysql"
	"github.com/hyperf/hf/data"
	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/di"
	"github.com/hyperf/hf/hftest"
	"github.com/hyperf/hf/hftest/factory"
	"github.com/hyperf/hf/hftest/fake"
)

type shop struct {
	*hftest.Client
	peer  *sql.DB
	probe *app.Probe
	jobs  *fake.Publisher
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func openShop(t *testing.T) shop {
	t.Helper()
	dsn := os.Getenv("SHOP_TEST_DSN")
	if dsn == "" {
		t.Fatal("missing disposable MySQL service")
	}
	t.Setenv("HF_ENV", "test")
	t.Setenv("HF_CONFIG_DIR", "config")
	t.Setenv("HF_CFG__DATABASE__DSN", dsn)
	t.Setenv("HF_CFG__DATABASE__WRITE_ADDRS", "")
	peer, err := sql.Open("mysql", dsn)
	must(t, err)
	t.Cleanup(func() {
		if err := peer.Close(); err != nil {
			t.Error(err)
		}
	})
	var version string
	must(t, peer.QueryRowContext(t.Context(), "SELECT VERSION()").Scan(&version))
	if !strings.HasPrefix(version, "8.4.") {
		t.Fatal("expected MySQL 8.4")
	}
	// Only drop tables this test created. Never truncate an existing table.
	create := func(name, columns string) {
		t.Helper()
		_, err := peer.ExecContext(t.Context(), "CREATE TABLE "+name+" ("+columns+") ENGINE=InnoDB")
		must(t, err)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := peer.ExecContext(ctx, "DROP TABLE "+name); err != nil {
				t.Error(err)
			}
		})
	}
	create("trial_order", "id BIGINT PRIMARY KEY, balance BIGINT NOT NULL, enabled BOOLEAN NOT NULL, quota BIGINT NOT NULL, remark VARCHAR(50)")
	create("trial_refund", "id VARCHAR(30) PRIMARY KEY, amount BIGINT NOT NULL")
	c := hftest.New(t, wired.Build)
	probe, err := di.Get[*app.Probe](c.App().Container)
	must(t, err)
	jobs, err := di.Get[*fake.Publisher](c.App().Container)
	must(t, err)
	orders := factory.New(func(id uint64) app.Order {
		return app.Order{ID: id, Balance: 10000, Enabled: true, Quota: 10, Remark: sql.NullString{String: "old", Valid: true}}
	})
	out := data.Within(t.Context(), peer, func(tx *data.Scope) error {
		return factory.CreateMany(t.Context(), tx.Nested, []app.Order{orders.Make(1)}, app.Insert)
	})
	if out.State != data.Committed || out.Err != nil {
		t.Fatal("setup", out)
	}
	return shop{c, peer, probe, jobs}
}

func (s shop) books(t *testing.T, balance, entries, attempts, published int) {
	t.Helper()
	var got, count, matching int
	must(t, s.peer.QueryRowContext(t.Context(), `SELECT balance,
		(SELECT COUNT(*) FROM trial_refund), (SELECT COUNT(*) FROM trial_refund WHERE id='refund-1' AND amount=2500)
		FROM trial_order WHERE id=1`).Scan(&got, &count, &matching))
	if got != balance || count != entries || matching != entries {
		t.Fatalf("balance=%d entries=%d matching=%d", got, count, matching)
	}
	status, err := s.Call(t.Context(), "refund status")
	must(t, err)
	want := fmt.Sprintf("%d %d %d %d", balance, entries, attempts, published)
	if status != want || len(s.jobs.Attempts()) != attempts || len(s.jobs.Published()) != published {
		t.Fatalf("command=%q attempts=%d published=%d, want %q", status, len(s.jobs.Attempts()), len(s.jobs.Published()), want)
	}
	t.Log("balance, entries, attempts, published:", status)
}

func TestRefund(t *testing.T) {
	for _, tc := range []struct {
		name                string
		status              int
		state               data.State
		pause               bool
		attempts, published int
	}{
		{"success", 200, data.Committed, true, 1, 1},
		{"after_write", 500, data.RolledBack, false, 0, 0},
		{"after_hook", 500, data.RolledBack, true, 0, 0},
		{"denied", 403, data.NotStarted, false, 0, 0},
		{"notify_failed", 200, data.Committed, true, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "notify_failed" {
				t.Setenv("SHOP_NOTIFY_FAIL", "1")
			}
			s := openShop(t)
			s.probe.Allow = tc.name != "denied"
			if tc.name == "after_write" {
				s.probe.AfterWrite = app.Injected
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			ready, release := make(chan struct{}), make(chan struct{})
			s.probe.BeforeCommit = func(ctx context.Context) error {
				close(ready)
				select {
				case <-release:
					if tc.name == "after_hook" {
						return app.Injected
					}
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			req := httptest.NewRequestWithContext(ctx, "POST", "/refund", strings.NewReader(`{"amount":2500}`))
			req.Header.Set("Content-Type", "application/json")
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- s.Do(req) }()
			var rec *httptest.ResponseRecorder
			var before int
			select {
			case <-ready:
				before = len(s.jobs.Attempts())
				var balance, count int
				err := s.peer.QueryRowContext(ctx, "SELECT balance,(SELECT COUNT(*) FROM trial_refund) FROM trial_order WHERE id=1").Scan(&balance, &count)
				close(release)
				rec = <-done
				must(t, err)
				if !tc.pause || balance != 10000 || count != 0 {
					t.Fatal("unexpected pre-commit state", balance, count)
				}
			case rec = <-done:
				if tc.pause {
					t.Fatal("did not reach the pre-commit barrier")
				}
			case <-ctx.Done():
				<-done
				t.Fatal("refund timed out")
			}
			hftest.AssertStatus(t, rec, tc.status)
			out := s.probe.Outcome
			if out.State != tc.state {
				t.Fatalf("outcome=%+v", out)
			}
			if tc.state == data.RolledBack && !errors.Is(out.Err, app.Injected) {
				t.Fatal("wrong rollback cause", out.Err)
			}
			if tc.state != data.Committed {
				if before != 0 {
					t.Fatalf("rollback leaked an attempt before commit: %d", before)
				}
				s.books(t, 10000, 0, 0, 0)
				return
			}
			s.books(t, 7500, 1, tc.attempts, tc.published)
			result, err := hftest.DecodeJSON[struct{ Refunded, Notified *bool }](rec)
			must(t, err)
			if result.Refunded == nil || !*result.Refunded || result.Notified == nil || *result.Notified != (tc.published == 1) {
				t.Fatal("wrong response", result)
			}
			a := s.jobs.Attempts()[0]
			if tc.published == 0 {
				if !errors.Is(out.Err, app.PublishFailed) || !errors.Is(a.Err, app.PublishFailed) {
					t.Fatal("missing committed callback error")
				}
			} else if out.Err != nil || a.Err != nil {
				t.Fatal("unexpected publish error", out.Err, a.Err)
			}
			var body struct{ Amount int }
			must(t, json.Unmarshal(a.Message.Payload, &body))
			if a.Message.ID != "refund-1" || a.Message.Name != "refund.notify" || body.Amount != 2500 {
				t.Fatal("wrong message")
			}
			if before != 0 {
				t.Fatalf("EARLY_NOTIFICATION: attempts before commit=%d", before)
			}
		})
	}
}

func TestBatch(t *testing.T) {
	s := openShop(t)
	ctx := t.Context()
	orders := factory.New(func(id uint64) app.Order { return app.Order{ID: id, Balance: 10000} })
	rows, err := orders.MakeMany(2, 3)
	must(t, err)
	rows[2].ID = 1 // duplicate the committed seed on row three
	outerHooks, batchHooks := 0, 0
	var batchErr error
	out := data.Within(ctx, s.peer, func(tx *data.Scope) error {
		if err := app.Insert(ctx, tx, orders.Make(9)); err != nil {
			return err
		}
		tx.AfterCommit(func(context.Context) error { outerHooks++; return nil })
		batchErr = app.Import(ctx, tx, rows, func(context.Context) error { batchHooks++; return nil })
		// The caller deliberately keeps the outer write and reports the rejected batch.
		return nil
	})
	if out.State != data.Committed || out.Err != nil || outerHooks != 1 || batchHooks != 0 {
		t.Fatal("outer transaction", out, outerHooks, batchHooks)
	}
	var ids string
	must(t, s.peer.QueryRowContext(ctx, "SELECT GROUP_CONCAT(id ORDER BY id) FROM trial_order").Scan(&ids))
	if ids != "1,9" {
		t.Fatal("partial batch", ids)
	}
	repo, err := app.Orders()
	must(t, err)
	hftest.AssertCount(t, s.peer, repo, database.Query{}, 2)
	if batchErr == nil {
		t.Fatal("SWALLOWED_BATCH: missing row-three conflict")
	}
	var conflict *mysql.MySQLError
	if !errors.As(batchErr, &conflict) || conflict.Number != 1062 || !strings.Contains(batchErr.Error(), "row 3:") {
		t.Fatalf("expected duplicate on third row, got %v", batchErr)
	}
}

func TestPatch(t *testing.T) {
	s := openShop(t)
	for _, tc := range []struct {
		body    string
		query   string
		enabled bool
		quota   int
		remark  sql.NullString
	}{
		{`{}`, "", true, 10, sql.NullString{String: "old", Valid: true}},
		{`{"enabled":false,"quota":0}`, "UPDATE `trial_order` SET `enabled` = ?, `quota` = ? WHERE `id` = ?", false, 0, sql.NullString{String: "old", Valid: true}},
		{`{"remark":null}`, "UPDATE `trial_order` SET `remark` = ? WHERE `id` = ?", false, 0, sql.NullString{}},
	} {
		s.probe.Writes = nil
		rec, err := s.JSON(t.Context(), "PATCH", "/order", json.RawMessage(tc.body))
		must(t, err)
		hftest.AssertStatus(t, rec, 200)
		s.books(t, 10000, 0, 0, 0)
		var enabled bool
		var quota int
		var remark sql.NullString
		must(t, s.peer.QueryRowContext(t.Context(), "SELECT enabled,quota,remark FROM trial_order WHERE id=1").Scan(&enabled, &quota, &remark))
		if !tc.enabled && enabled && quota == 0 {
			t.Fatal("LOST_FALSE: enabled remained true")
		}
		if enabled != tc.enabled || quota != tc.quota || remark != tc.remark || strings.Join(s.probe.Writes, ";") != tc.query {
			t.Fatal(tc.body, enabled, quota, remark, s.probe.Writes)
		}
	}
}
