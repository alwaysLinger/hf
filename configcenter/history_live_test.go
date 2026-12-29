package configcenter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"
)

// TestLiveHistory is invoked separately by each isolated service fixture.
// Never write to a pre-existing key in Nacos or etcd.
func TestLiveHistory(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var src Source
	var publish func(string)
	var name string
	switch {
	case os.Getenv("M5_CONFIG_APOLLO") != "":
		// Materialize the two releases in distinct H2 namespaces. The fixture
		// selects which release to read, without staging an Apollo Admin API.
		a := &Apollo{URL: local(t, "M5_CONFIG_APOLLO"), AppID: "SampleApp", Cluster: "default", Namespace: "previous", IP: "127.0.0.1"}
		var applied []string
		c, err := NewWithHistory(a, func(_ context.Context, s Snapshot) error {
			applied = append(applied, string(s.Data))
			return nil
		}, 2)
		check(err)
		_, err = c.Refresh(ctx)
		check(err)
		a.Namespace = "application"
		_, err = c.Refresh(ctx)
		check(err)
		check(c.Rollback(ctx, "m5-1", "previous-1"))
		if !c.Pinned() {
			t.Fatal("rollback not pinned")
		}
		check(c.Resume(ctx, "previous-1"))
		if changed, err := c.Refresh(ctx); changed || err != nil || c.Pinned() {
			t.Fatal("304 after resume", err)
		}
		aData, bData := `{"timeout":"50"}`, `{"timeout":"100"}`
		if !slices.Equal(applied, []string{aData, bData, aData, bData}) {
			t.Fatal(applied)
		}
		t.Log("Apollo: two namespaces, local pin and resume verified; 304 unchanged")
		return
	case os.Getenv("M5_CONFIG_NACOS") != "":
		n := Nacos{URL: local(t, "M5_CONFIG_NACOS"), DataID: fmt.Sprintf("history-%d.json", time.Now().UnixNano()), Group: "M14"}
		name, src = "Nacos", n
		publish = func(body string) { publishNacos(t, ctx, n, body) }
	case os.Getenv("M5_CONFIG_ETCD") != "":
		e := Etcd{URL: local(t, "M5_CONFIG_ETCD"), Key: fmt.Sprintf("/m14/%d", time.Now().UnixNano())}
		name, src = "etcd", e
		publish = func(body string) { check(e.Put(ctx, []byte(body), 0)) }
	default:
		t.Skip("requires disposable config service")
	}
	var applied []string
	c, err := NewWithHistory(src, func(ctx context.Context, s Snapshot) error {
		if string(s.Data) == `{"bad":true}` {
			return ErrInvalid
		}
		applied = append(applied, string(s.Data))
		return nil
	}, 3)
	check(err)
	put := func(body string) string {
		t.Helper()
		publish(body)
		for {
			s, err := src.Fetch(ctx)
			if err == nil && string(s.Data) == body {
				return s.Version
			}
			if err != nil && !errors.Is(err, ErrNotFound) {
				t.Fatal(err)
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(80 * time.Millisecond):
			}
		}
	}
	a, b, d := `{"weight":1}`, `{"weight":2}`, `{"weight":3}`
	first := put(a)
	_, err = c.Refresh(ctx)
	check(err)
	second := put(b)
	_, err = c.Refresh(ctx)
	check(err)
	check(c.Rollback(ctx, second, first))
	put(`{"bad":true}`)
	if !errors.Is(c.Resume(ctx, first), ErrInvalid) || !c.Pinned() {
		t.Fatal("invalid release unpinned the center")
	}
	last := put(d)
	if changed, err := c.Refresh(ctx); err != nil || changed || !c.Pinned() {
		t.Fatal("overrode pin", err)
	}
	check(c.Resume(ctx, first))
	if c.Pinned() || !slices.Equal(applied, []string{a, b, a, d}) || !slices.Equal(c.Versions(), []string{last, first, second}) {
		t.Fatal(applied, c.Versions())
	}
	t.Logf("%s: A -> B -> pinned A -> C; rejected invalid resume without losing the pin", name)
}
