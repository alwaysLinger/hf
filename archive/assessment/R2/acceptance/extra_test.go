// Independent tests against the unchanged public API. There is no real SMS provider.
package acceptance

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/hf2/lead"
	"github.com/mattn/go-sqlite3"
)

type traceKey struct{}
type requestMeta struct{ tenant, id, trace string }
type cacheProbe struct{ checks atomic.Int64 }

func (p *cacheProbe) Evict(ctx context.Context, tenant, id string) error {
	m := ctx.Value(traceKey{}).(requestMeta)
	if tenant != m.tenant || (id != "" && id != m.id) || m.trace != "trace/"+tenant+"/"+m.id {
		return fmt.Errorf("unexpected identity %s %s %#v", tenant, id, m)
	}
	p.checks.Add(1)
	return nil
}
func TestConcurrentTrace(t *testing.T) {
	v, _, _ := sqlite3.Version()
	t.Log("Go SQLite", v)
	for n, create := range map[string]func(*lead.Store) lead.Service{"manual": lead.Manual, "generated": lead.Generated} {
		t.Run(n, func(t *testing.T) {
			st, e := lead.Open(filepath.Join(t.TempDir(), "app.db"))
			if e != nil {
				t.Fatal(e)
			}
			defer st.Close()
			svc := create(st)
			p := new(cacheProbe)
			var wg sync.WaitGroup
			for i := 0; i < 64; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					id := fmt.Sprint(i)
					tenant := fmt.Sprintf("tenant%d", i%2)
					m := requestMeta{tenant, id, "trace/" + tenant + "/" + id}
					ctx := context.WithValue(t.Context(), traceKey{}, m)
					child := context.WithValue(ctx, traceKey{}, requestMeta{})
					if child.Value(traceKey{}) == m || ctx.Value(traceKey{}) != m {
						t.Error("wrong parent identity")
					}
					out, err := svc.Submit(lead.WithCache(ctx, p), lead.Input{Tenant: tenant, ID: id})
					if err != nil || !out.Created || out.Tenant != tenant || out.ID != id {
						t.Error(out, err)
					}
				}()
			}
			wg.Wait()
			if p.checks.Load() != 128 {
				t.Fatal(p.checks.Load())
			}
			t.Log("64 requests, 2 tenants, 128 cache context checks")
		})
	}
}

// Simulate a downstream that applied a side effect but did not respond before
// deadline. Use the existing claim observer, without changing the measured worker.
func TestUncertainDownstream(t *testing.T) {
	for n, create := range map[string]func(*lead.Store) lead.Service{"manual": lead.Manual, "generated": lead.Generated} {
		t.Run(n, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "app.db")
			st, e := lead.Open(path)
			if e != nil {
				t.Fatal(e)
			}
			defer st.Close()
			db, e := sql.Open("sqlite3", path)
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			if _, err := create(st).Submit(t.Context(), lead.Input{Tenant: "A", ID: "1"}); err != nil {
				t.Fatal(err)
			}
			var received, effects atomic.Int32
			var keys sync.Map
			sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				first := received.Add(1) == 1
				if _, seen := keys.LoadOrStore(r.Header.Get("Idempotency-Key"), true); !seen {
					effects.Add(1)
				}
				if first {
					select {
					case <-r.Context().Done():
					case <-time.After(time.Second):
					}
					return
				}
				w.WriteHeader(204)
			}))
			defer sink.Close()
			run := func() (bool, error, error) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var cause error
				ctx = lead.WithObserver(ctx, func(stage string) {
					if stage != "claim" {
						return
					}
					call, finish := context.WithTimeout(ctx, 200*time.Millisecond)
					defer finish()
					req, _ := http.NewRequestWithContext(call, "POST", sink.URL, nil)
					req.Header.Set("Idempotency-Key", "A/1")
					resp, err := sink.Client().Do(req)
					if err != nil {
						cause = err
						cancel()
						return
					}
					resp.Body.Close()
					if resp.StatusCode != 204 {
						t.Fatal(resp.StatusCode)
					}
				})
				ok, err := st.ConsumeOne(ctx)
				return ok, err, cause
			}
			if ok, err, cause := run(); !ok || !errors.Is(err, context.Canceled) || !errors.Is(cause, context.DeadlineExceeded) || effects.Load() != 1 {
				t.Fatal(ok, err, cause, effects.Load())
			}
			var until int64
			var done, att, count int
			check := func() {
				t.Helper()
				if err := db.QueryRow("SELECT lease_us,done,attempts,(SELECT COUNT(*) FROM notifications) FROM outbox").Scan(&until, &done, &att, &count); err != nil {
					t.Fatal(err)
				}
			}
			check()
			if done != 0 || att != 1 || count != 0 {
				t.Fatal(done, att, count)
			}
			if ok, e := st.ConsumeOne(t.Context()); ok || e != nil {
				t.Fatal(ok, e)
			}
			time.Sleep(time.Until(time.UnixMicro(until)) + 10*time.Millisecond)
			if ok, e, cause := run(); !ok || e != nil || cause != nil {
				t.Fatal(ok, e, cause)
			}
			check()
			if done != 1 || att != 2 || count != 1 || received.Load() != 2 || effects.Load() != 1 {
				t.Fatal(done, att, count, received.Load(), effects.Load())
			}
			t.Log("first downstream effect preceded 200ms timeout; clock lease 5s, attempts=2, requests=2, deduplicated effects=1, local notifications=1")
		})
	}
}
