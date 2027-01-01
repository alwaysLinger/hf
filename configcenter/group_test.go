package configcenter

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestGroupJSON(t *testing.T) {
	ctx := t.Context()
	value := func(data string) Source {
		return SourceFunc(func(context.Context) (Snapshot, error) {
			return Snapshot{"v1", []byte(data)}, nil
		})
	}
	t.Run("order", func(t *testing.T) {
		const big = ` {"app.name":"shop","ttl":"20","id":9007199254740993} `
		const want = `{"a":` + big + `,"b":{}}`
		parts := []JSONPart{{"b", value("{}")}, {"a", value(big)}}
		group, err := GroupJSON(parts...)
		if err != nil || parts[0].Name != "b" {
			t.Fatal("input changed", err)
		}
		parts[0], parts[1] = parts[1], parts[0]
		other, err := GroupJSON(parts...)
		if err != nil {
			t.Fatal(err)
		}
		parts[0].Name = "changed"
		var applied int
		center, err := New(SourceFunc(func(ctx context.Context) (Snapshot, error) {
			return group.Fetch(ctx)
		}), func(_ context.Context, s Snapshot) error {
			if string(s.Data) != want || s.Version != fmt.Sprintf("%x", sha256.Sum256([]byte(want))) {
				t.Fatal("lost original values or unstable encoding")
			}
			applied++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if changed, err := center.Refresh(ctx); err != nil || !changed {
			t.Fatal("initial refresh", err)
		}
		group = other
		if changed, err := center.Refresh(ctx); err != nil || changed || applied != 1 {
			t.Fatal("same group applied twice", err)
		}
	})
	t.Run("invalid", func(t *testing.T) {
		a := JSONPart{"a", value("{}")}
		for _, parts := range [][]JSONPart{nil, {a, a}, {{"a", nil}}, {{"", a.Source}}, {{"a.b", a.Source}}, {{"1a", a.Source}}, {{`a"`, a.Source}}} {
			if src, err := GroupJSON(parts...); !errors.Is(err, ErrInvalid) || src != nil {
				t.Fatal("invalid group", err)
			}
		}
		// One extra level for the enclosing group would exceed encoding/json's limit.
		deep := `{"x":` + strings.Repeat("[", 9999) + "0" + strings.Repeat("]", 9999) + "}"
		for _, data := range []string{deep, "", "[]", "null", "1", `"{}"`, "{}{}", "{", "{\"a\":\"\xff\"}"} {
			src, err := GroupJSON(a, JSONPart{"b", value(data)})
			if err != nil {
				t.Fatal(err)
			}
			if s, err := src.Fetch(ctx); !errors.Is(err, ErrInvalid) || len(s.Data) != 0 || s.Version != "" {
				t.Fatal("invalid object or partial result", err)
			}
		}
	})
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		calls := 0
		src := SourceFunc(func(context.Context) (Snapshot, error) {
			calls++
			cancel()
			return Snapshot{"v1", []byte("{}")}, nil
		})
		group, err := GroupJSON(JSONPart{"a", src}, JSONPart{"b", src})
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := group.Fetch(ctx); !errors.Is(err, context.Canceled) || calls != 1 {
				t.Fatal("fetch continued after cancellation", err, calls)
			}
		}
		single, err := GroupJSON(JSONPart{"a", src})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel = context.WithCancel(t.Context())
		defer cancel()
		if _, err := single.Fetch(ctx); !errors.Is(err, context.Canceled) || calls != 2 {
			t.Fatal("last fetch ignored cancellation", err, calls)
		}
	})
	t.Run("limit", func(t *testing.T) {
		const overhead = len(`{"a":{"x":""},"b":{}}`)
		data := `{"x":"` + strings.Repeat("x", maxResponse-overhead) + `"}`
		a := SourceFunc(func(context.Context) (Snapshot, error) {
			return Snapshot{"v1", []byte(data)}, nil
		})
		group, err := GroupJSON(JSONPart{"a", a}, JSONPart{"b", value("{}")})
		if err != nil {
			t.Fatal(err)
		}
		apply := func(_ context.Context, s Snapshot) error {
			if len(s.Data) != maxResponse {
				t.Fatal("unexpected length", len(s.Data))
			}
			return nil
		}
		plain, err := New(group, apply)
		if err != nil {
			t.Fatal(err)
		}
		history, err := NewWithHistory(group, apply, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, center := range []*Center{plain, history} {
			if changed, err := center.Refresh(ctx); err != nil || !changed {
				t.Fatal("exact limit", err)
			}
		}
		data = strings.Replace(data, "xx", "xxx", 1)
		for _, center := range []*Center{plain, history} {
			if changed, err := center.Refresh(ctx); !errors.Is(err, ErrInvalid) || changed || len(center.Versions()) != 1 {
				t.Fatal("oversized group", err)
			}
		}
	})
}
