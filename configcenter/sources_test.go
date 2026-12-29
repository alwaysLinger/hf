package configcenter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
			case 2:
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
	c, _ := New(a, func(ctx context.Context, s Snapshot) error {
		count++
		if count == 2 {
			return ErrInvalid
		}
		return nil
	})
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
	for _, cursor := range []int64{-1, 7} {
		if next, err := a.Wait(t.Context(), cursor); err != nil || next != 7 {
			t.Fatal(next, err)
		}
	}
	t.Log("Apollo HTTP fixture: 200, 304, apply failure retried with last accepted releaseKey, 503 kept r2; namespace notification -1 -> 7 -> 7")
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
