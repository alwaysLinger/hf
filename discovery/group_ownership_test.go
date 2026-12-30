package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestM38GroupOwnership(t *testing.T) {
	t.Run("nacosCatalog", checkNacosCatalog)
	for _, mode := range []string{"lost", "occupied", "replacement", "unreadable", "canceled", "denied", "filtered"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var mu sync.Mutex
			entries := map[string]map[string]string{}
			var calls []string
			if mode == "occupied" {
				entries["b"] = map[string]string{"other": "owner"}
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				path := strings.TrimPrefix(r.URL.Path, "/v1/agent/service/")
				switch {
				case r.Method == "GET":
					if mode == "filtered" && path == "b" {
						w.Header().Set("X-Consul-Results-Filtered-By-ACLs", "true")
						w.WriteHeader(404)
						return
					}
					if mode == "denied" && path == "b" {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					meta, ok := entries[path]
					if !ok {
						w.WriteHeader(404)
						return
					}
					if mode == "unreadable" && path == "b" {
						w.WriteHeader(503)
						return
					}
					json.NewEncoder(w).Encode(map[string]any{"ID": path, "Meta": meta})
				case path == "register":
					var v struct {
						ID   string
						Meta map[string]string
					}
					if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
						t.Error(err)
						w.WriteHeader(400)
						return
					}
					entries[v.ID] = v.Meta
					calls = append(calls, "+"+v.ID)
					if v.ID == "b" {
						switch mode {
						case "lost", "unreadable":
							w.WriteHeader(502)
						case "replacement":
							entries["a"] = map[string]string{"other": "owner"}
						case "canceled":
							cancel()
						}
					}
				case strings.HasPrefix(path, "deregister/"):
					id := strings.TrimPrefix(path, "deregister/")
					calls = append(calls, "-"+id)
					delete(entries, id)
				default:
					t.Error("unexpected path", path)
					w.WriteHeader(400)
				}
			}))
			defer srv.Close()
			registry, err := NewConsul(Config{Endpoint: srv.URL})
			require(t, err)
			node := Node{"http://127.0.0.1:12345", 1}
			reg, err := RegisterGroup(ctx, registry, []Instance{{"one", "a", node}, {"two", "b", node}})
			if mode == "replacement" {
				require(t, err)
				require(t, reg.Close())
			} else if reg != nil || err == nil {
				if reg != nil {
					reg.Close()
				}
				t.Fatal("expected startup failure")
			}
			mu.Lock()
			defer mu.Unlock()
			want := []string{"+a", "+b", "-b", "-a"}
			switch mode {
			case "occupied":
				want = []string{"+a", "-a"}
				if entries["b"]["other"] != "owner" {
					t.Fatal("pre-existing record overwritten")
				}
			case "replacement":
				want = want[:3]
				if entries["a"]["other"] != "owner" {
					t.Fatal("replacement removed")
				}
			case "unreadable":
				want = []string{"+a", "+b", "-a"}
				if !strings.Contains(err.Error(), "502") || !strings.Contains(err.Error(), "503") {
					t.Fatal("lost probe or startup error", err)
				}
			case "lost":
				if !errors.Is(err, ErrResponse) {
					t.Fatal(err)
				}
			case "canceled":
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case "filtered":
				want = []string{"+a", "-a"}
				if !errors.Is(err, ErrResponse) {
					t.Fatal("accepted filtered view", err)
				}
			case "denied":
				want = []string{"+a", "-a"}
				if !strings.Contains(err.Error(), "403") {
					t.Fatal("ignored denied registration lookup", err)
				}
			}
			if !slices.Equal(calls, want) {
				t.Fatalf("events %v want %v", calls, want)
			}
		})
	}
}

// A page of 1000 is still sufficient to withdraw an existing member. Adding
// another could make the next lookup incomplete and block rollback.
func checkNacosCatalog(t *testing.T) {
	const size = 1000
	services := make([]map[string]string, size)
	hosts := make([]map[string]any, size)
	for i := range size {
		services[i] = map[string]string{"name": "orders" + strconv.Itoa(i), "groupName": "test"}
		hosts[i] = map[string]any{"ip": "127.0.0.1", "port": 8000 + i, "metadata": map[string]string{groupOwnerKey: "test-owner"}}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("pageSize") != "1000" || q.Get("pageNo") != "1" || r.Method != "GET" {
			t.Error("unexpected catalog request", r.Method, r.URL)
			w.WriteHeader(400)
			return
		}
		switch r.URL.Path {
		case "/nacos/v1/ns/catalog/services":
			count := size
			if q.Get("serviceNameParam") == "truncated" {
				count++
			}
			json.NewEncoder(w).Encode(map[string]any{"serviceList": services, "count": count})
		case "/nacos/v1/ns/catalog/instances":
			json.NewEncoder(w).Encode(map[string]any{"list": hosts, "count": size})
		default:
			t.Error(r.URL)
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	n, err := NewNacos(Config{Endpoint: srv.URL, Group: "test"})
	require(t, err)
	v := Instance{"orders999", "mine", Node{"http://127.0.0.1:8999", 1}}
	if owner, ok, err := n.RegistrationOwner(t.Context(), v); err != nil || !ok || owner != "test-owner" {
		t.Fatalf("last record on full page: owner=%q found=%v err=%v", owner, ok, err)
	}
	v.Node.URL = "http://127.0.0.1:9000"
	for _, service := range []string{"orders999", "orders", "truncated"} {
		v.Service = service
		if _, _, err := n.RegistrationOwner(t.Context(), v); !errors.Is(err, ErrResponse) {
			t.Errorf("accepted new key on full or truncated page for %s: %v", service, err)
		}
	}
}
