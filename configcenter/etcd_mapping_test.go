package configcenter_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/hyperf/hf/config"
	"github.com/hyperf/hf/configcenter"
)

// The shop owns the field list, missing-key policy and JSON representation.
type shopField struct {
	key, name string
	required  bool
}

func shopSource(e configcenter.Etcd, prefix string, fields ...shopField) (configcenter.Source, error) {
	if prefix == "" || len(fields) == 0 {
		return nil, configcenter.ErrInvalid
	}
	fields = slices.Clone(fields)
	names := make([]string, len(fields))
	for i, f := range fields {
		if !strings.HasPrefix(f.key, prefix) || strings.Contains(f.name, ".") {
			return nil, configcenter.ErrInvalid
		}
		names[i] = "shop." + f.name
	}
	if config.CheckMounts(names...) != nil {
		return nil, configcenter.ErrInvalid
	}

	return configcenter.SourceFunc(func(ctx context.Context) (configcenter.Snapshot, error) {
		rows, err := e.Prefix(ctx, prefix)
		if err != nil {
			return configcenter.Snapshot{}, err
		}
		next := make(map[string]json.RawMessage)
		for _, f := range fields {
			row, ok := rows[f.key]
			if !ok {
				if f.required {
					return configcenter.Snapshot{}, configcenter.ErrNotFound
				}
				continue
			}
			if !utf8.Valid(row.Data) || !json.Valid(row.Data) {
				return configcenter.Snapshot{}, configcenter.ErrInvalid
			}
			next[f.name] = row.Data
		}
		// Marshal sorts map keys. Only the selected content identifies a release.
		data, err := json.Marshal(next)
		if err != nil || len(data) > 1<<20 {
			return configcenter.Snapshot{}, configcenter.ErrInvalid
		}
		if err := ctx.Err(); err != nil {
			return configcenter.Snapshot{}, err
		}
		return configcenter.Snapshot{Version: fmt.Sprintf("%x", sha256.Sum256(data)), Data: data}, nil
	}), nil
}

// TestEtcdMapping runs the shop example against a local v3 HTTP fixture.
func TestEtcdMapping(t *testing.T) {
	const prefix = "/shop/"
	banner := shopField{prefix + "banner", "offer", false}
	limit := shopField{prefix + "limit", "limit", true}

	t.Run("refresh", func(t *testing.T) {
		type row struct {
			Key   []byte `json:"key"`
			Value []byte `json:"value"`
			Rev   string `json:"mod_revision"`
		}
		sale := row{[]byte(banner.key), []byte(`"sale"`), "1"}
		ten := row{[]byte(limit.key), []byte("10"), "2"}
		other := row{[]byte(prefix + "unknown"), []byte{0xff}, "3"}
		rewrite := row{ten.Key, ten.Value, "4"}
		restored := row{sale.Key, sale.Value, "6"}
		large := []byte(`"` + strings.Repeat("a", 1<<20) + `"`)
		type step struct {
			rows     []row
			more     bool
			wantErr  error
			applies  int
			hasOffer bool
		}
		steps := []step{
			{[]row{sale, ten}, false, nil, 1, true},
			{[]row{ten, sale}, false, nil, 1, true}, // reversed range
			{[]row{ten, other, sale}, false, nil, 1, true},
			{[]row{sale, rewrite}, false, nil, 1, true},
			{[]row{rewrite}, false, nil, 2, false}, // same max revision
			{[]row{rewrite, restored}, false, nil, 3, true},
			{[]row{restored}, false, configcenter.ErrNotFound, 3, true},
			{nil, false, configcenter.ErrNotFound, 3, true},
			{[]row{ten}, true, configcenter.ErrInvalid, 3, true},
			{[]row{ten, {sale.Key, []byte("{"), "9"}}, false, configcenter.ErrInvalid, 3, true},
			{[]row{ten, {sale.Key, []byte{'"', 0xff, '"'}, "10"}}, false, configcenter.ErrInvalid, 3, true},
			{[]row{ten, {sale.Key, large, "11"}}, false, configcenter.ErrInvalid, 3, true},
			{[]row{{ten.Key, []byte("-1"), "12"}}, false, configcenter.ErrInvalid, 3, true},
			{[]row{ten, {sale.Key, []byte("123"), "13"}}, false, configcenter.ErrInvalid, 3, true},
		}
		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			i := int(requests.Add(1)) - 1
			var q struct {
				Key   []byte
				End   []byte `json:"range_end"`
				Limit string
			}
			if i >= len(steps) || r.Method != "POST" || r.URL.Path != "/v3/kv/range" ||
				json.NewDecoder(r.Body).Decode(&q) != nil || string(q.Key) != prefix || string(q.End) != "/shop0" || q.Limit != "1000" {
				t.Error("expected one bounded prefix read per refresh")
				http.Error(w, "unexpected request", 400)
				return
			}
			if err := json.NewEncoder(w).Encode(map[string]any{
				"header": map[string]string{"revision": fmt.Sprint(i + 2)},
				"kvs":    steps[i].rows, "more": steps[i].more,
			}); err != nil {
				t.Error(err)
			}
		}))
		defer srv.Close()
		src, err := shopSource(configcenter.Etcd{URL: srv.URL}, prefix, banner, limit)
		if err != nil {
			t.Fatal(err)
		}
		repo := config.New(nil)
		calls := 0
		c, err := configcenter.NewWithHistory(src, func(ctx context.Context, s configcenter.Snapshot) error {
			next, err := config.ParseProfile(s.Data)
			n, _ := next["limit"].(int)
			if err != nil || n <= 0 {
				return configcenter.ErrInvalid
			}
			if offer, present := next["offer"]; present {
				if _, ok := offer.(string); !ok {
					return configcenter.ErrInvalid
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			repo.Set("shop", next)
			calls++
			return nil
		}, 3)
		if err != nil {
			t.Fatal(err)
		}
		state := func(data string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(data))) }
		const full, reduced = `{"limit":10,"offer":"sale"}`, `{"limit":10}`
		a, b := state(full), state(reduced)
		history := [][]string{nil, {a}, {b, a}, {a, b}}
		for i, s := range steps {
			previous := calls
			changed, err := c.Refresh(t.Context())
			if !errors.Is(err, s.wantErr) || changed != (s.applies != previous) || calls != s.applies || int(requests.Load()) != i+1 {
				t.Fatalf("step %d: changed=%v err=%v applies=%d requests=%d", i, changed, err, calls, requests.Load())
			}
			want := reduced
			var offer any
			if s.hasOffer {
				want, offer = full, "sale"
			}
			current, ok := c.Current()
			if !ok || string(current.Data) != want || current.Version != state(want) ||
				repo.Has("shop.offer") != s.hasOffer || repo.Get("shop.offer", nil) != offer || repo.Get("shop.limit", nil) != 10 {
				t.Fatalf("step %d: reader state or version mismatch", i)
			}
			if !slices.Equal(c.Versions(), history[calls]) {
				t.Fatalf("step %d: history changed", i)
			}
		}
	})

	t.Run("invalid", func(t *testing.T) {
		for _, field := range []shopField{
			{prefix + "x", "limit", false},
			{prefix + "x", "limit.value", false},
			{"/other/x", "x", false},
			{prefix + "x", "", false},
		} {
			if _, err := shopSource(configcenter.Etcd{}, prefix, limit, field); !errors.Is(err, configcenter.ErrInvalid) {
				t.Fatal("invalid mapping accepted")
			}
		}
	})

	t.Run("empty", func(t *testing.T) {
		// An absent optional field produces {} only for a complete range.
		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"header":{"revision":"1"},"more":%t}`, requests.Add(1) > 1)
		}))
		defer srv.Close()
		src, err := shopSource(configcenter.Etcd{URL: srv.URL}, prefix, banner)
		if err != nil {
			t.Fatal(err)
		}
		s, err := src.Fetch(t.Context())
		if err != nil || string(s.Data) != "{}" {
			t.Fatal("complete empty range", err)
		}
		if s, err := src.Fetch(t.Context()); !errors.Is(err, configcenter.ErrInvalid) || s.Data != nil {
			t.Fatal("accepted truncated range", err)
		}
	})

	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cancel()
			fmt.Fprint(w, `{"header":{"revision":"1"}}`)
		}))
		defer srv.Close()
		src, err := shopSource(configcenter.Etcd{URL: srv.URL}, prefix, banner)
		if err != nil {
			t.Fatal(err)
		}
		c, err := configcenter.New(src, func(context.Context, configcenter.Snapshot) error {
			t.Error("applied canceled read")
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if changed, err := c.Refresh(ctx); changed || !errors.Is(err, context.Canceled) || len(c.Versions()) != 0 {
			t.Fatal("canceled refresh", changed, err)
		}
	})
}
