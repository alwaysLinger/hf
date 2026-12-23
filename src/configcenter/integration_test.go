package configcenter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/discovery"
)

func TestLiveEtcdRouting(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	e := Etcd{URL: local(t, "M5_CONFIG_ETCD"), Key: fmt.Sprintf("/routes/%d", time.Now().UnixNano())}
	id, err := e.Grant(ctx, 15)
	if err != nil {
		t.Fatal(err)
	}
	pool := discovery.New()
	c, err := New(e, func(_ context.Context, s Snapshot) error {
		var nodes []discovery.Node
		if json.Unmarshal(s.Data, &nodes) != nil || nodes == nil {
			return ErrInvalid
		}
		return pool.Replace(nodes)
	})
	if err != nil {
		t.Fatal(err)
	}
	refresh := func(payload string, wantErr error, wantNode string) {
		t.Helper()
		if err := e.Put(ctx, []byte(payload), id); err != nil {
			t.Fatal(err)
		}
		changed, err := c.Refresh(ctx)
		if changed != (wantErr == nil) || !errors.Is(err, wantErr) {
			t.Fatal(changed, err)
		}
		n, err := pool.Next()
		if wantNode == "" {
			if !errors.Is(err, discovery.ErrNoNodes) {
				t.Fatal(err)
			}
		} else if err != nil || n.URL != wantNode {
			t.Fatal(n, err)
		}
	}
	refresh(`[{"url":"http://a.test","weight":2}]`, nil, "http://a.test")
	refresh(`[{"url":"http://b.test"},{"url":"invalid"}]`, discovery.ErrInvalid, "http://a.test")
	refresh(`[{"url":"http://b.test"}]`, nil, "http://b.test")
	refresh(`[]`, nil, "")
	if err := e.Revoke(ctx, id); err != nil {
		t.Fatal(err)
	}
	t.Log("etcd -> discovery.Pool: A, rejected mixed revision kept A, B, explicit empty drained")
}
