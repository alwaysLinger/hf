package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/discovery"
)

func TestNacosRecovery(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"hosts":[{"ip":"127.0.0.1","port":19505,"healthy":true}]}`)
	}))
	defer server.Close()

	n, err := discovery.NewNacos(discovery.Config{Endpoint: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	pool := discovery.New()
	if err := pool.SetMaxSnapshotAge(15 * time.Second); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- n.Watch(ctx, "billing", pool, 50*time.Millisecond, func(err error) {
			t.Log("refresh", err)
		})
	}()

	for pool.Len() == 0 && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	node, err := pool.Next()
	if err != nil || node.URL != "http://127.0.0.1:19505" {
		t.Fatal(node, err)
	}
}
