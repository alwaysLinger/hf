package configcenter_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hyperf/hf/config"
	"github.com/hyperf/hf/configcenter"
)

// The application owns one fixed root. Check existing mounts before fetching.
func loadPolicy(ctx context.Context, repo *config.Repository, src configcenter.Source, mounts ...string) (*configcenter.Center, error) {
	if err := config.CheckMounts(append([]string{"policy"}, mounts...)...); err != nil {
		return nil, err
	}
	if repo.Has("policy") {
		return nil, configcenter.ErrConflict
	}
	center, err := configcenter.NewWithHistory(src, func(ctx context.Context, s configcenter.Snapshot) error {
		next, err := config.ParseProfile(s.Data)
		if err != nil {
			return configcenter.ErrInvalid
		}
		// {} clears the policy. Otherwise ttl is required and flag is nullable.
		if ttl, _ := next["ttl"].(int); len(next) > 0 && ttl <= 0 {
			return configcenter.ErrInvalid
		}
		for k, v := range next {
			if k == "ttl" {
				continue
			}
			if _, ok := v.(bool); k != "flag" || v != nil && !ok {
				return configcenter.ErrInvalid
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		repo.Set("policy", next)
		return nil
	}, 4)
	if err != nil {
		return nil, err
	}
	if _, err := center.Refresh(ctx); err != nil {
		return nil, err
	}
	return center, nil
}

func Example() {
	src := configcenter.SourceFunc(func(context.Context) (configcenter.Snapshot, error) {
		return configcenter.Snapshot{Version: "v1", Data: []byte(`{"ttl":10,"flag":true}`)}, nil
	})
	repo := config.New(nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	center, err := loadPolicy(ctx, repo, src)
	if err != nil {
		panic(err)
	}

	// Start serving only after the first successful refresh.
	done := make(chan error, 1)
	go func() { done <- center.Run(ctx, time.Minute, nil) }()
	policy := repo.Get("policy", nil).(map[string]any)
	fmt.Println("cache enabled", policy["flag"] == true)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		panic(err)
	}
	// Output: cache enabled true
}

type policySource struct {
	next  configcenter.Snapshot
	calls int
}

func (s *policySource) Fetch(context.Context) (configcenter.Snapshot, error) {
	s.calls++
	if s.next.Version == "" {
		return configcenter.Snapshot{}, configcenter.ErrNotFound
	}
	return s.next, nil
}

func TestCenterRepository(t *testing.T) {
	v1 := configcenter.Snapshot{Version: "v1", Data: []byte(`{"ttl":10,"flag":true}`)}
	v2 := configcenter.Snapshot{Version: "v2", Data: []byte(`{"ttl":20}`)}
	first := map[string]any{"ttl": 10, "flag": true}
	second := map[string]any{"ttl": 20}
	start := func(t *testing.T, src configcenter.Source) (*config.Repository, *configcenter.Center) {
		t.Helper()
		repo := config.New(map[string]any{"app": "local"})
		c, err := loadPolicy(t.Context(), repo, src, "app")
		if err != nil {
			t.Fatal(err)
		}
		return repo, c
	}
	check := func(t *testing.T, r *config.Repository, c *configcenter.Center, want configcenter.Snapshot, values map[string]any) {
		t.Helper()
		got, ok := c.Current()
		if !ok || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(r.Get("policy", nil), values) || r.Get("app", nil) != "local" {
			t.Fatalf("unexpected state after applying %s", want.Version)
		}
	}

	t.Run("startup", func(t *testing.T) {
		src := &policySource{next: v1}
		repo := config.New(nil)
		for _, mount := range []string{"http", "*", "policy", "policy.child"} {
			if c, err := loadPolicy(t.Context(), repo, src, mount); err == nil || c != nil || src.calls != 0 {
				t.Fatal("invalid mount reached the source", mount)
			}
		}
		repo.Set("policy", "owned")
		if _, err := loadPolicy(t.Context(), repo, src); !errors.Is(err, configcenter.ErrConflict) || src.calls != 0 || repo.Get("policy", nil) != "owned" {
			t.Fatal("overwrote a local root")
		}
		for _, next := range []configcenter.Snapshot{{}, {Version: "bad", Data: []byte(`{"ttl":0}`)}} {
			r := config.New(nil)
			if c, err := loadPolicy(t.Context(), r, &policySource{next: next}); err == nil || c != nil || r.Has("policy") {
				t.Fatal("started without valid configuration")
			}
		}
	})

	t.Run("replace", func(t *testing.T) {
		ctx := t.Context()
		src := &policySource{next: v1}
		r, c := start(t, src)
		check(t, r, c, v1, first)
		src.next = configcenter.Snapshot{Version: "bad", Data: []byte(`{"ttl":-1}`)}
		if changed, err := c.Refresh(ctx); changed || !errors.Is(err, configcenter.ErrInvalid) {
			t.Fatal("invalid ttl", err)
		}
		check(t, r, c, v1, first)
		src.next = configcenter.Snapshot{Version: "v1", Data: v2.Data}
		if changed, err := c.Refresh(ctx); changed || !errors.Is(err, configcenter.ErrConflict) {
			t.Fatal("reused version", err)
		}
		check(t, r, c, v1, first)
		src.next = v2
		if changed, err := c.Refresh(ctx); !changed || err != nil {
			t.Fatal("replace", err)
		}
		check(t, r, c, v2, second)
		if err := c.Rollback(ctx, "v2", "v1"); err != nil || !c.Pinned() {
			t.Fatal("rollback", err)
		}
		check(t, r, c, v1, first)
		src.next = configcenter.Snapshot{Version: "v3", Data: []byte(`{"ttl":30,"flag":null}`)}
		before := src.calls
		if changed, err := c.Refresh(ctx); err != nil || changed || src.calls != before {
			t.Fatal("fetched while pinned")
		}
		if err := c.Resume(ctx, "v1"); err != nil || c.Pinned() {
			t.Fatal("resume", err)
		}
		check(t, r, c, src.next, map[string]any{"ttl": 30, "flag": nil})
		src.next = configcenter.Snapshot{Version: "empty", Data: []byte("{}")}
		if changed, err := c.Refresh(ctx); err != nil || !changed {
			t.Fatal("clear", err)
		}
		check(t, r, c, src.next, map[string]any{})
	})

	t.Run("invalid", func(t *testing.T) {
		src := &policySource{next: v1}
		r, c := start(t, src)
		for i, body := range []string{
			`null`, `{"flag":true}`, `{"ttl":null}`, `{"ttl":"private"}`, `{"ttl":20,"flag":1}`,
			`{"ttl":20,"extra":false}`, `{"ttl":20,"app.name":"private"}`, `{"ttl":10,"ttl":20}`,
			`{"ttl":20} {}`, `{"ttl":20}` + strings.Repeat(" ", 1<<20),
		} {
			src.next = configcenter.Snapshot{Version: "bad", Data: []byte(body)}
			if changed, err := c.Refresh(t.Context()); changed || !errors.Is(err, configcenter.ErrInvalid) || strings.Contains(err.Error(), "private") {
				t.Fatalf("invalid candidate %d was accepted or exposed", i)
			}
			check(t, r, c, v1, first)
		}
		src.next = configcenter.Snapshot{}
		if changed, err := c.Refresh(t.Context()); changed || !errors.Is(err, configcenter.ErrNotFound) {
			t.Fatal("missing source", err)
		}
		check(t, r, c, v1, first)
	})

	t.Run("cancel", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			calls := 0
			r, c := start(t, configcenter.SourceFunc(func(ctx context.Context) (configcenter.Snapshot, error) {
				calls++
				if calls == 1 {
					return v1, nil
				}
				<-ctx.Done()
				return v2, nil
			}))
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- c.Run(ctx, time.Minute, nil) }()
			synctest.Wait()
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) || calls != 2 {
				t.Fatal("poll loop did not stop during fetch", err)
			}
			check(t, r, c, v1, first)
		})
	})

	t.Run("concurrent", func(t *testing.T) {
		src := &policySource{next: v1}
		r, c := start(t, src)
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for range 200 {
					got := r.Get("policy", nil)
					if !reflect.DeepEqual(got, first) && !reflect.DeepEqual(got, second) {
						t.Error("partial policy")
						return
					}
				}
			})
		}
		for range 50 {
			for _, src.next = range []configcenter.Snapshot{v2, v1} {
				if changed, err := c.Refresh(t.Context()); err != nil || !changed {
					t.Error("update", err)
				}
			}
		}
		wg.Wait()
	})
}

// The group's wire format is more permissive than a profile. Validate the
// complete object before replacing the root, even when only one part changed.
func TestGroupRepository(t *testing.T) {
	app := &policySource{next: configcenter.Snapshot{Version: "a1", Data: []byte(`{"timeout":"100"}`)}}
	prev := &policySource{next: configcenter.Snapshot{Version: "b1", Data: []byte(`{"timeout":"50"}`)}}
	group, err := configcenter.GroupJSON(
		configcenter.JSONPart{Name: "application", Source: app},
		configcenter.JSONPart{Name: "previous", Source: prev},
	)
	if err != nil {
		t.Fatal(err)
	}
	repo := config.New(nil)
	center, err := configcenter.New(group, func(_ context.Context, s configcenter.Snapshot) error {
		values, err := config.ParseProfile(s.Data)
		if err != nil {
			return err
		}
		repo.Set("policy", values)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if changed, err := center.Refresh(ctx); !changed || err != nil {
		t.Fatal("initial group", err)
	}
	app.next = configcenter.Snapshot{Version: "a2", Data: []byte(`{"timeout":"200"}`)}
	for _, data := range []string{`{"app.name":"shop"}`, `{"s":"` + strings.Repeat("x", 1<<20) + `"}`} {
		prev.next = configcenter.Snapshot{Version: "b2", Data: []byte(data)}
		if _, err := group.Fetch(ctx); err != nil {
			t.Fatal("rejected valid JSON at the source", err)
		}
		if changed, err := center.Refresh(ctx); changed || err == nil ||
			repo.Get("policy.application.timeout", nil) != "100" || repo.Get("policy.previous.timeout", nil) != "50" {
			t.Fatal("incompatible profile changed the repository")
		}
	}
	prev.next = configcenter.Snapshot{Version: "b3", Data: []byte("{}")}
	if changed, err := center.Refresh(ctx); !changed || err != nil ||
		repo.Get("policy.application.timeout", nil) != "200" ||
		!reflect.DeepEqual(repo.Get("policy.previous", nil), map[string]any{}) {
		t.Fatal("clear only the previous partition", err)
	}
}
