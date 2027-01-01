package configcenter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestApollo(t *testing.T) {
	var pulls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Error("method", r.Method)
		}
		q := r.URL.Query()
		switch r.URL.Path {
		case "/configs/shop/default/rpc":
			if q.Get("ip") != "127.0.0.1" {
				t.Error("missing IP")
			}
			w.Header().Set("Content-Type", "application/json")
			switch pulls.Add(1) {
			case 1:
				if q.Has("releaseKey") {
					t.Error("unexpected cursor")
				}
				fmt.Fprint(w, `{"releaseKey":"r1","configurations":{"weight":"1"}}`)
			case 2, 6:
				if q.Get("releaseKey") != "r1" {
					t.Error("wrong cursor")
				}
				w.WriteHeader(http.StatusNotModified)
			case 3, 4:
				if q.Get("releaseKey") != "r1" {
					t.Error("advanced before acceptance")
				}
				fmt.Fprint(w, `{"releaseKey":"r2","configurations":{"weight":"2"}}`)
			default:
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		case "/notifications/v2":
			if q.Get("appId") != "shop" || q.Get("cluster") != "default" {
				t.Error(q)
			}
			switch q.Get("notifications") {
			case `[{"namespaceName":"rpc","notificationId":-1}]`:
				fmt.Fprint(w, `[{"namespaceName":"other","notificationId":100},{"namespaceName":"rpc","notificationId":7}]`)
			case `[{"namespaceName":"rpc","notificationId":7}]`:
				w.WriteHeader(http.StatusNotModified)
			default:
				t.Error("notification input", q)
				w.WriteHeader(400)
			}
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	a := Apollo{URL: server.URL, AppID: "shop", Cluster: "default", Namespace: "rpc", IP: "127.0.0.1"}
	count := 0
	c, _ := NewWithHistory(a, func(ctx context.Context, s Snapshot) error {
		count++
		if count == 2 {
			return ErrInvalid
		}
		return nil
	}, 2)
	for i, want := range []bool{true, false, false, true, false} {
		changed, err := c.Refresh(t.Context())
		if changed != want || (err != nil) != (i == 2 || i == 4) {
			t.Fatal(i, changed, err)
		}
		s, ok := c.Current()
		expected := "r1"
		if i >= 3 {
			expected = "r2"
		}
		if !ok || s.Version != expected {
			t.Fatal(s)
		}
	}
	if count != 3 {
		t.Fatal(count)
	}
	if err := c.Rollback(t.Context(), "r2", "r1"); err != nil || !c.Pinned() {
		t.Fatal("rollback", err)
	}
	if err := c.Resume(t.Context(), "r1"); err != nil || c.Pinned() || count != 4 || pulls.Load() != 6 {
		t.Fatal("conditional 304 must unpin without reapplying", err, c.Pinned(), count, pulls.Load())
	}
	for _, cursor := range []int64{-1, 7} {
		if next, err := a.Wait(t.Context(), cursor); err != nil || next != 7 {
			t.Fatal(next, err)
		}
	}
	t.Log("Apollo HTTP fixture: 200, 304, apply failure retried with last accepted releaseKey, 503 kept r2; namespace notification -1 -> 7 -> 7")
}

func TestUnconditional304(t *testing.T) {
	ctx := t.Context()
	var revision atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("releaseKey") {
			t.Error("unexpected conditional request")
		}
		if n := revision.Load(); n > 0 {
			fmt.Fprintf(w, "v%d", n)
			return
		}
		w.WriteHeader(http.StatusNotModified)
	}))
	defer srv.Close()
	nacos := Nacos{URL: srv.URL, Group: "shop", DataID: "policy"}
	for _, src := range []Source{
		nacos,
		Etcd{URL: srv.URL, Key: "/policy"},
		Apollo{URL: srv.URL, AppID: "shop", Cluster: "default", Namespace: "policy"},
	} {
		if _, err := src.Fetch(ctx); !errors.Is(err, ErrInvalid) {
			t.Errorf("%T unconditional fetch: %v", src, err)
		}
	}

	var applied []string
	c, err := NewWithHistory(SourceFunc(nacos.Fetch), func(_ context.Context, s Snapshot) error {
		applied = append(applied, string(s.Data))
		return nil
	}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := c.Refresh(ctx); changed || !errors.Is(err, ErrInvalid) || len(c.Versions()) != 0 {
		t.Errorf("initial 304: changed=%v err=%v versions=%v", changed, err, c.Versions())
	}
	accept := func(n int32) string {
		t.Helper()
		revision.Store(n)
		if changed, err := c.Refresh(ctx); !changed || err != nil {
			t.Fatal(n, changed, err)
		}
		revision.Store(0)
		s, _ := c.Current()
		return s.Version
	}
	first := accept(1)
	if changed, err := c.Refresh(ctx); changed || !errors.Is(err, ErrInvalid) || !slices.Equal(c.Versions(), []string{first}) {
		t.Errorf("304 after v1: changed=%v err=%v versions=%v", changed, err, c.Versions())
	}
	second := accept(2)
	if err := c.Rollback(ctx, second, first); err != nil {
		t.Fatal(err)
	}
	if err := c.Resume(ctx, first); !errors.Is(err, ErrInvalid) || !c.Pinned() {
		t.Fatalf("304 during resume: err=%v pinned=%v", err, c.Pinned())
	}
	if s, ok := c.Current(); !ok || string(s.Data) != "v1" || !slices.Equal(c.Versions(), []string{first, second}) {
		t.Fatal("lost pinned snapshot or history", c.Versions())
	}
	revision.Store(3)
	if err := c.Resume(ctx, first); err != nil || c.Pinned() || !slices.Equal(applied, []string{"v1", "v2", "v1", "v3"}) {
		t.Fatal("resume", err, c.Pinned(), applied)
	}
}

func TestHTTPFailures(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var hits atomic.Int32
	cancelNow := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		hits.Add(1)
		if r.URL.Path != "/nacos/v1/cs/configs" || q.Get("tenant") != "深圳" || q.Get("group") != "a/b" {
			t.Error(r.URL)
		}
		switch q.Get("dataId") {
		case "redirect":
			http.Redirect(w, r, "/elsewhere", 302)
		case "large":
			fmt.Fprint(w, strings.Repeat("x", maxResponse+1))
		case "gone":
			w.WriteHeader(404)
		case "cancel":
			close(cancelNow)
			<-r.Context().Done()
		case "a+b":
			fmt.Fprint(w, "raw text")
		default:
			t.Error(q)
		}
	}))
	defer srv.Close()
	n := Nacos{URL: srv.URL, Group: "a/b", Tenant: "深圳"}
	for _, key := range []string{"a+b", "redirect", "large", "gone", "cancel"} {
		n.DataID = key
		scope, stop := context.WithTimeout(ctx, 3*time.Second)
		if key == "cancel" {
			go func() {
				select {
				case <-cancelNow:
					stop()
				case <-scope.Done():
				}
			}()
		}
		s, err := n.Fetch(scope)
		stop()
		switch key {
		case "a+b":
			if err != nil || string(s.Data) != "raw text" {
				t.Fatal(s, err)
			}
		case "gone":
			if !errors.Is(err, ErrNotFound) {
				t.Fatal(err)
			}
		case "large":
			if !errors.Is(err, ErrInvalid) {
				t.Fatal(err)
			}
		case "cancel":
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		default:
			if err == nil {
				t.Fatal("unexpected redirect")
			}
		}
	}
	if hits.Load() != 5 {
		t.Fatal(hits.Load())
	}
}

func TestPrefixBoundary(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Key []byte
			End []byte `json:"range_end"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		if string(in.Key) != "a\xff" || string(in.End) != "b" {
			t.Error(in)
		}
		fmt.Fprint(w, `{"header":{"revision":"42"},"more":true}`)
	}))
	defer srv.Close()
	if _, err := (Etcd{URL: srv.URL}).Prefix(t.Context(), "a\xff"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestEtcdPrefixRange(t *testing.T) {
	type kv struct {
		Key      []byte `json:"key"`
		Revision string `json:"mod_revision"`
	}
	rows := make([]kv, 1001)
	for i := range rows {
		rows[i] = kv{[]byte(fmt.Sprintf("/shop/%d", i)), "1"}
	}
	for _, tc := range []struct {
		name  string
		rows  []kv
		count any
		valid bool
	}{
		{"empty", nil, nil, true},
		{"omitted", rows[:1], nil, true},
		{"numeric", rows[:1], 1, true},
		{"limit", rows[:1000], "1000", true},
		{"overflow", rows, nil, false},
		{"duplicate", []kv{rows[0], rows[0]}, "2", false},
		{"mismatch", rows[:1], "2", false},
		{"undercount", rows[:1], 0, false},
		{"malformed", rows[:1], "?", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body := map[string]any{"header": map[string]string{"revision": "2"}}
				if tc.rows != nil {
					body["kvs"] = tc.rows
				}
				if tc.count != nil {
					body["count"] = tc.count
				}
				if err := json.NewEncoder(w).Encode(body); err != nil {
					t.Error(err)
				}
			}))
			defer srv.Close()
			got, err := (Etcd{URL: srv.URL}).Prefix(t.Context(), "/shop/")
			if tc.valid {
				if err != nil || len(got) != len(tc.rows) {
					t.Fatal("complete range", len(got), err)
				}
			} else if got != nil || !errors.Is(err, ErrInvalid) {
				t.Fatal("invalid range", len(got), err)
			}
		})
	}
}

func TestZooKeeperAdapter(t *testing.T) {
	z := ZooKeeper{Get: func(ctx context.Context, path string) ([]byte, int64, error) {
		if path != "/conf" {
			t.Fatal(path)
		}
		return []byte("not JSON"), 12, nil
	}}
	if _, err := z.Fetch(t.Context()); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}
