package app

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hyperf/hf/discovery"
)

func TestSnapshotExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := discovery.New()
		if err := pool.SetMaxSnapshotAge(15 * time.Second); err != nil {
			t.Fatal(err)
		}
		nodes := []discovery.Node{{URL: "http://127.0.0.1:19504/rpc"}}
		if err := pool.Replace(nodes); err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Second)
		if _, err := pool.Next(); !errors.Is(err, discovery.ErrStaleSnapshot) {
			t.Fatalf("expected expiry, got %v", err)
		}
		if err := pool.Replace(nodes); err != nil {
			t.Fatal(err)
		}
		if n, err := pool.Next(); err != nil || n.URL != nodes[0].URL {
			t.Fatal(n, err)
		}
	})
}
