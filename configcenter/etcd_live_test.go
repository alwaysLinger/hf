package configcenter_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/hyperf/hf/configcenter"
)

func TestLiveEtcdMapping(t *testing.T) {
	addr := os.Getenv("M5_CONFIG_ETCD")
	if addr == "" {
		t.Skip("use .github/checks/services/registry-config.sh")
	}
	u, err := url.Parse(addr)
	if err != nil || u.Port() == "" || addr != "http://127.0.0.1:"+u.Port() {
		t.Fatal("requires disposable loopback etcd")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e := configcenter.Etcd{URL: addr}
	prefix := fmt.Sprintf("/shop/%d/", time.Now().UnixNano())
	banner, limit := prefix+"banner", prefix+"limit"
	read := func() map[string]configcenter.Snapshot {
		t.Helper()
		rows, err := e.Prefix(ctx, prefix)
		must(err)
		return rows
	}
	if len(read()) != 0 {
		t.Fatal("expected unused prefix")
	}
	t.Cleanup(func() {
		// Runs after the lease cleanups, even if the test failed.
		if rows, err := e.Prefix(context.Background(), prefix); err != nil || len(rows) != 0 {
			t.Error("expected empty prefix after revocation", err)
		}
	})

	// Each lease can be revoked independently to remove just one field.
	put := func(key, value string) func() {
		t.Helper()
		id, err := e.Grant(ctx, 60)
		must(err)
		revoke := func() {
			t.Helper()
			if id != 0 {
				cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
				defer stop()
				must(e.Revoke(cleanup, id))
				id = 0
			}
		}
		t.Cleanup(revoke)
		kv := e
		kv.Key = key
		must(kv.Put(ctx, []byte(value), id))
		return revoke
	}

	src, err := shopSource(e, prefix, shopField{banner, "offer", false}, shopField{limit, "limit", true})
	must(err)
	var calls int
	var visible string
	c, err := configcenter.NewWithHistory(src, func(_ context.Context, s configcenter.Snapshot) error {
		calls++
		visible = string(s.Data)
		return nil
	}, 3)
	must(err)
	check := func(n int, want string, pinned bool) string {
		t.Helper()
		current, ok := c.Current()
		if !ok || calls != n || visible != want || string(current.Data) != want || c.Pinned() != pinned {
			t.Fatalf("unexpected reader state after %d applies, pinned=%t", calls, c.Pinned())
		}
		return current.Version
	}
	refresh := func(n int, want string, wantErr error) string {
		t.Helper()
		before := calls
		changed, err := c.Refresh(ctx)
		if !errors.Is(err, wantErr) || changed != (n > before) {
			t.Fatal("refresh", changed, err)
		}
		return check(n, want, false)
	}

	const full, reduced = `{"limit":10,"offer":"sale"}`, `{"limit":10}`
	removeBanner := put(banner, `"sale"`)
	put(limit, "10")
	a := refresh(1, full, nil)
	// Diagnostic reads outside Refresh prove the maximum revision stays put.
	before := read()
	first, err := strconv.ParseInt(before[banner].Version, 10, 64)
	must(err)
	last, err := strconv.ParseInt(before[limit].Version, 10, 64)
	must(err)
	removeBanner()
	after := read()
	if len(before) != 2 || first >= last || len(after) != 1 || after[limit].Version != before[limit].Version {
		t.Fatal("expected deletion to preserve the maximum mod_revision")
	}
	b := refresh(2, reduced, nil)
	put(banner, `"sale"`)
	if refresh(3, full, nil) != a || a == b {
		t.Fatal("versions must follow mapped content")
	}
	put(prefix+"other", "ignored")
	refresh(3, full, nil)
	removeLimit := put(limit, "10")
	refresh(3, full, nil)
	removeLimit()
	refresh(3, full, configcenter.ErrNotFound)
	if !slices.Equal(c.Versions(), []string{a, b}) {
		t.Fatal("no-op or failed reads changed history")
	}
	must(c.Rollback(ctx, a, b))
	check(4, reduced, true)
	if err := c.Resume(ctx, b); !errors.Is(err, configcenter.ErrNotFound) {
		t.Fatal("resume without required key", err)
	}
	check(4, reduced, true)
	put(limit, "10")
	must(c.Resume(ctx, b))
	if check(5, full, false) != a || !slices.Equal(c.Versions(), []string{a, b}) {
		t.Fatal("unexpected version after resume")
	}
	t.Logf("etcd: max mod_revision=%d before and after deletion, offer present -> absent -> present -> pinned absent -> present, %d applies", last, calls)
}
