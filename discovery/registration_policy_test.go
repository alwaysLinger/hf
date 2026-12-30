package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestRegistrationPolicy(t *testing.T) {
	var mu sync.Mutex
	var entry *struct {
		ID   string
		Meta map[string]string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/v1/agent/service/register":
			if err := json.NewDecoder(r.Body).Decode(&entry); err != nil {
				t.Error(err)
				w.WriteHeader(400)
			}
		case "/v1/agent/service/deregister/hf-r06":
			entry = nil
		case "/v1/agent/service/hf-r06":
			if entry == nil {
				w.WriteHeader(404)
				return
			}
			json.NewEncoder(w).Encode(entry)
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	verifyRegistrationPolicy(t, srv.URL, true)
}

// A wrapper must see the writes too, even when delegating ownership lookups.
type wrappedRegistry struct {
	OwnershipRegistry
	writes int
}

func (w *wrappedRegistry) Register(ctx context.Context, v Instance) error {
	w.writes++
	return w.OwnershipRegistry.Register(ctx, v)
}

// Embedding OwnershipRegistry alone hides the optional Nacos heartbeat.
func (w *wrappedRegistry) withHeartbeat() OwnershipRegistry {
	type beater interface {
		Heartbeat(context.Context, Instance) error
	}
	if b, ok := w.OwnershipRegistry.(beater); ok {
		return struct {
			*wrappedRegistry
			beater
		}{w, b}
	}
	return w
}

func verifyRegistrationPolicy(t *testing.T, endpoint string, consul bool) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	v := Instance{"hf-r06", "hf-r06", Node{server.URL, 1}}
	client := func(h *http.Client) OwnershipRegistry {
		cfg := Config{Endpoint: endpoint, Group: "HF_R06", Client: h}
		if consul {
			c, err := NewConsul(cfg)
			require(t, err)
			return c
		}
		n, err := NewNacos(cfg)
		require(t, err)
		return n
	}
	// Use an independent client to read the full agent or catalog, including
	// unhealthy instances. Allow for short propagation delays on a single node.
	observer := client(nil)
	expect := func(t *testing.T, present bool) string {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			owner, found, err := observer.RegistrationOwner(t.Context(), v)
			require(t, err)
			if found == present {
				return owner
			}
			if time.Now().After(deadline) {
				t.Fatalf("found=%v want=%v", found, present)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	for _, adapter := range []string{"native", "wrapper"} {
		for _, kind := range []string{"single", "group"} {
			t.Run(adapter+"/"+kind, func(t *testing.T) {
				ctx := t.Context()
				lost := errors.New("lost registration response")
				var reads, writes, deletes int
				var reject, lose, deny, blockRetry bool
				r := client(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					register := req.URL.Path == "/v1/agent/service/register" || req.Method == "POST" && req.URL.Path == prefix
					switch {
					case register:
						writes++
					case req.Method == "GET":
						reads++
					case strings.HasPrefix(req.URL.Path, "/v1/agent/service/deregister/") || req.Method == "DELETE" && req.URL.Path == prefix:
						deletes++
					}
					if register && reject || req.Method == "GET" && deny {
						if req.Body != nil {
							req.Body.Close()
						}
						return &http.Response{StatusCode: 403, Body: http.NoBody}, nil
					}
					res, err := http.DefaultTransport.RoundTrip(req)
					if err == nil && res.StatusCode == 200 && register && lose {
						defer res.Body.Close()
						_, err = io.Copy(io.Discard, res.Body)
						require(t, err)
						expect(t, true)
						deny = blockRetry
						return nil, lost
					}
					return res, err
				})})
				wrapped := &wrappedRegistry{OwnershipRegistry: r}
				if adapter == "wrapper" {
					r = wrapped.withHeartbeat()
				}
				start := func(ctx context.Context, p RegistrationPolicy) (*Registration, error) {
					if kind == "single" {
						return p.RegisterScoped(ctx, r, v)
					}
					return p.RegisterGroup(ctx, r, []Instance{v})
				}
				// A write-only client may still use the ordinary policy. A denied
				// preflight or rejected registration must never cause a delete.
				expect(t, false)
				deny = true
				reg, err := start(ctx, AcknowledgedOnly)
				require(t, err)
				if owner := expect(t, true); owner != "" {
					t.Fatal("unexpected owner")
				}
				require(t, reg.Close())
				expect(t, false)
				if reads != 0 || writes != 1 || deletes != 1 {
					t.Fatalf("write-only reads=%d writes=%d deletes=%d", reads, writes, deletes)
				}
				fail := func(p RegistrationPolicy, cause error) error {
					t.Helper()
					reg, err := start(ctx, p)
					if reg != nil || !errors.Is(err, cause) {
						t.Fatalf("got reg=%v err=%v want %v", reg, err, cause)
					}
					return err
				}
				fail(VerifyOwnership, ErrResponse)
				if writes != 1 || deletes != 1 {
					t.Fatal("mutation on denied lookup")
				}
				deny = false
				reject = true
				fail(VerifyOwnership, ErrResponse)
				expect(t, false)
				if writes != 2 || deletes != 1 {
					t.Fatal("rejected write withdrawn")
				}
				reject = false

				// Observe the write before dropping its reply. Only a matching
				// marker permits the unacknowledged write to be withdrawn.
				lose = true
				fail(AcknowledgedOnly, lost)
				if owner := expect(t, true); owner != "" || deletes != 1 {
					t.Fatal("unexpected cleanup of unverified write")
				}
				require(t, observer.Deregister(ctx, v))
				expect(t, false)
				fail(VerifyOwnership, lost)
				expect(t, false)
				if deletes != 2 {
					t.Fatal("lost reply did not cause verified cleanup")
				}
				blockRetry = true
				err = fail(VerifyOwnership, lost)
				var cleanup *RegistrationCleanupError
				if !errors.As(err, &cleanup) || !errors.Is(err, ErrResponse) || deletes != 2 || expect(t, true) == "" {
					t.Fatal("missing rollback failure", err)
				}
				deny = false
				lose = false
				require(t, cleanup.Retry(ctx))
				expect(t, false)
				if deletes != 3 {
					t.Fatal("failed rollback not retried")
				}

				// Close after a canceled parent also uses a fresh cleanup context.
				run, cancel := context.WithCancel(ctx)
				defer cancel()
				reg, err = start(run, VerifyOwnership)
				require(t, err)
				if expect(t, true) == "" {
					t.Fatal("missing marker")
				}
				cancel()
				select {
				case <-reg.Done():
				case <-time.After(5 * time.Second):
					t.Fatal("cleanup timeout")
				}
				require(t, reg.Close())
				require(t, reg.Close())
				expect(t, false)
				if deletes != 4 {
					t.Fatal("duplicate or missing withdrawal")
				}

				// Ownership changes while the read permission is unavailable.
				// A retry must reread the marker before removing anything.
				reg, err = start(ctx, VerifyOwnership)
				require(t, err)
				old := expect(t, true)
				deny = true
				if err := reg.Close(); !errors.As(err, &cleanup) || !errors.Is(err, ErrResponse) {
					t.Fatal("cleanup failure missing", err)
				}
				deny = false
				require(t, observer.Deregister(ctx, v))
				expect(t, false)
				other, err := VerifyOwnership.RegisterScoped(ctx, observer, v)
				require(t, err)
				defer other.Close()
				replacement := expect(t, true)
				require(t, cleanup.Retry(ctx))
				if replacement == "" || replacement == old || expect(t, true) != replacement || deletes != 4 {
					t.Fatal("replacement was not preserved")
				}
				require(t, other.Close())
				expect(t, false)
				if adapter == "wrapper" && wrapped.writes != writes {
					t.Fatal("wrapper bypassed")
				}
			})
		}
	}
}

// Hiding the optional ownership interface must fail closed, before any write.
func TestRegistrationPolicyUnsupported(t *testing.T) {
	plain := new(groupRegistry)
	v := Instance{"svc", "a", Node{"http://localhost:8080", 1}}
	for _, p := range []RegistrationPolicy{VerifyOwnership, 255} {
		if reg, err := p.RegisterScoped(t.Context(), plain, v); reg != nil || !errors.Is(err, ErrInvalid) {
			t.Fatal("single", reg, err)
		}
		if reg, err := p.RegisterGroup(t.Context(), plain, []Instance{v}); reg != nil || !errors.Is(err, ErrInvalid) {
			t.Fatal("group", reg, err)
		}
	}
	if len(plain.events) != 0 {
		t.Fatal("unsupported registry received a write", plain.events)
	}
}

type retryRegistry struct {
	Registry
	markers map[string]string
	calls   []string
}

func (r *retryRegistry) Register(ctx context.Context, v Instance) error {
	r.markers[v.ID] = RegistrationMarker(ctx)
	if v.ID == "b" {
		return ErrResponse
	}
	return nil
}
func (r *retryRegistry) RegistrationOwner(_ context.Context, v Instance) (string, bool, error) {
	r.calls = append(r.calls, "?"+v.ID)
	owner, found := r.markers[v.ID]
	return owner, found, nil
}
func (r *retryRegistry) Deregister(_ context.Context, v Instance) error {
	r.calls = append(r.calls, "-"+v.ID)
	if v.ID == "b" {
		return ErrMissing
	}
	delete(r.markers, v.ID)
	return nil
}

func TestRegistrationPolicyRetry(t *testing.T) {
	r := &retryRegistry{markers: map[string]string{}}
	node := Node{"http://localhost:8080", 1}
	group := []Instance{{"one", "a", node}, {"two", "b", node}}
	reg, err := VerifyOwnership.RegisterGroup(t.Context(), r, group)
	var cleanup *RegistrationCleanupError
	if reg != nil || !errors.Is(err, ErrResponse) || !errors.Is(err, ErrMissing) || !errors.As(err, &cleanup) {
		t.Fatal("missing rollback errors", err)
	}
	if !slices.Equal(r.calls, []string{"?a", "?b", "?b", "-b", "?a", "-a"}) || len(r.markers) != 1 || r.markers["b"] == "" {
		t.Fatal("partial rollback", r.calls)
	}
	r.calls = nil
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := cleanup.Retry(canceled); !errors.Is(err, context.Canceled) || len(r.calls) != 0 {
		t.Fatal("ignored cancellation", err, r.calls)
	}
	// The record now lacks a marker. Never retry a deletion on that basis.
	r.markers["b"] = ""
	require(t, cleanup.Retry(t.Context()))
	if !slices.Equal(r.calls, []string{"?b"}) {
		t.Fatal("retried unrelated or unowned writes", r.calls)
	}
}

type canceledHeartbeat struct {
	*retryRegistry
	started chan struct{}
	failure error
}

func (r *canceledHeartbeat) Heartbeat(ctx context.Context, _ Instance) error {
	close(r.started)
	<-ctx.Done()
	return fmt.Errorf("heartbeat: %w", errors.Join(ctx.Err(), r.failure))
}

func TestRegistrationPolicyHeartbeatCancellation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure error
	}{
		{"cancel only", nil},
		{"cancel and registry failure", ErrResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &canceledHeartbeat{
					retryRegistry: &retryRegistry{markers: map[string]string{}},
					started:       make(chan struct{}),
					failure:       tc.failure,
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				v := Instance{"svc", "a", Node{"http://127.0.0.1:8080", 1}}
				reg, err := VerifyOwnership.RegisterScoped(ctx, r, v)
				require(t, err)
				<-r.started
				cancel()
				<-reg.Done()
				err = reg.Close()
				if len(r.markers) != 0 {
					t.Fatal("cancellation left registrations behind")
				}
				if tc.failure == nil {
					require(t, err)
				} else if !errors.Is(err, tc.failure) || !errors.Is(err, context.Canceled) {
					t.Fatalf("lost heartbeat cause: %v", err)
				}
			})
		})
	}
}

func TestRegistrationPolicyNacosHeartbeat(t *testing.T) {
	t.Run("native", func(t *testing.T) { checkNacosHeartbeat(t, false) })
	t.Run("wrapper", func(t *testing.T) { checkNacosHeartbeat(t, true) })
}

func checkNacosHeartbeat(t *testing.T, wrapped bool) {
	synctest.Test(t, func(t *testing.T) {
		var owner string
		var calls []string
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			body := "ok"
			switch req.URL.Path {
			case nacosCatalog + "services":
				body = `{"count":0,"serviceList":[]}`
				if owner != "" {
					body = `{"count":1,"serviceList":[{"name":"svc","groupName":"DEFAULT_GROUP"}]}`
				}
			case nacosCatalog + "instances":
				body = `{"count":1,"list":[{"ip":"127.0.0.1","port":8080,"metadata":{"hf_group_owner":"` + owner + `"}}]}`
			case prefix, prefix + "/beat":
				calls = append(calls, req.Method)
				var metadata map[string]string
				require(t, json.Unmarshal([]byte(req.URL.Query().Get("metadata")), &metadata))
				marker := metadata[groupOwnerKey]
				if marker == "" || owner != "" && marker != owner {
					t.Error("marker lost or changed")
				}
				owner = marker
				if req.Method == "PUT" {
					body = `{"code":20404}`
				}
			default:
				t.Error(req.URL.Path)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		n, err := NewNacos(Config{Endpoint: "http://127.0.0.1:8848", Client: client})
		require(t, err)
		var r OwnershipRegistry = n
		if wrapped {
			r = (&wrappedRegistry{OwnershipRegistry: n}).withHeartbeat()
		}
		reg, err := VerifyOwnership.RegisterScoped(t.Context(), r, Instance{"svc", "a", Node{"http://127.0.0.1:8080", 1}})
		require(t, err)
		time.Sleep(6 * time.Second)
		require(t, reg.Close())
		t.Log("register, heartbeat, renew, withdraw", calls)
		if !slices.Equal(calls, []string{"POST", "PUT", "POST", "DELETE"}) {
			t.Fatal(calls)
		}
	})
}
