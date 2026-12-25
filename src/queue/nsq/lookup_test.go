package nsq

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/queue"
)

var _ map[Driver]struct{}

func TestLookupInputs(t *testing.T) {
	cfg := Config{Address: "127.0.0.1:4150", Topic: "orders", Channel: "billing"}
	for _, addrs := range [][]string{nil, {""}, {"http://localhost:4161"}, {"host:0"}, {"host:65536"}, {"host:1", "host:1"}} {
		if d, err := NewWithLookupd(cfg, addrs, time.Second); err == nil {
			d.Close()
			t.Fatal(addrs)
		}
	}
	addrs := []string{"127.0.0.1:4161", "[::1]:4161"}
	for _, wait := range []time.Duration{0, time.Millisecond, 6 * time.Minute} {
		if d, err := NewWithLookupd(cfg, addrs, wait); err == nil {
			d.Close()
			t.Fatal(wait)
		}
	}
	d, err := NewWithLookupd(cfg, addrs, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	addrs[0] = "changed"
	if d.lookup.addresses[0] != "127.0.0.1:4161" {
		t.Fatal("borrowed caller addresses")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := d.Consume(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	d.Close()
	d.Close()
	if err := d.Consume(t.Context(), nil); !errors.Is(err, queue.ErrClosed) {
		t.Fatal(err)
	}
}

func TestLiveLookupRecovery(t *testing.T) {
	bin := os.Getenv("M30_NSQD")
	if os.Getenv("M30_LIVE") != "1" || !filepath.IsAbs(bin) {
		t.Skip("requires disposable lookupd and nsqd")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	httpClient := &http.Client{Timeout: time.Second}
	defer httpClient.CloseIdleConnections()
	const lookup = "127.0.0.1:14161"
	cfg := Config{Address: "127.0.0.1:14150", Topic: "lookup_" + rand.Text(), Channel: "worker"}
	d, err := NewWithLookupd(cfg, []string{lookup}, 150*time.Millisecond)
	check(err)
	defer d.Close()
	until := func(label string, ready func() bool) {
		t.Helper()
		for !ready() {
			if ctx.Err() != nil {
				t.Fatal(label, ctx.Err())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	nodes := func(count int) {
		t.Helper()
		until("lookup membership", func() bool {
			req, err := http.NewRequestWithContext(ctx, "GET", "http://"+lookup+"/lookup?topic="+cfg.Topic, nil)
			check(err)
			req.Header.Set("Accept", "application/vnd.nsq; version=1.0")
			resp, err := httpClient.Do(req)
			if err != nil {
				return false
			}
			defer resp.Body.Close()
			var list struct{ Producers []json.RawMessage }
			return resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&list) == nil && len(list.Producers) == count
		})
	}
	dir := t.TempDir()
	var child *exec.Cmd
	stopNode := func() {
		if child != nil {
			_ = child.Process.Signal(syscall.SIGTERM)
			err := child.Wait()
			child = nil
			check(err)
		}
	}
	defer stopNode()
	startNode := func() {
		child = exec.CommandContext(ctx, bin, "--tcp-address=127.0.0.1:15150", "--http-address=127.0.0.1:15151",
			"--https-address=", "--broadcast-address=127.0.0.1", "--lookupd-tcp-address=127.0.0.1:14160",
			"--node-id=32", "--mem-queue-size=0", "--sync-every=1", "--data-path="+dir)
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			child = nil
			t.Fatal(err)
		}
		until("second nsqd", func() bool {
			resp, err := httpClient.Get("http://127.0.0.1:15151/ping")
			if err != nil {
				return false
			}
			resp.Body.Close()
			return resp.StatusCode == 200
		})
	}
	run, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	got := make(chan string, 8)
	go func() {
		done <- d.Consume(run, func(ctx context.Context, m queue.Message) error {
			select {
			case got <- m.ID:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	deliver := func(second bool, id string) {
		t.Helper()
		pub, endpoint := d, "127.0.0.1:14151"
		if second {
			cfgB := cfg
			cfgB.Address = "127.0.0.1:15150"
			other, err := New(cfgB)
			check(err)
			defer other.Close()
			pub, endpoint = other, "127.0.0.1:15151"
		}
		m, err := queue.NewMessage(id, "save", id)
		check(err)
		check(pub.Publish(ctx, m))
		select {
		case actual := <-got:
			if actual != id {
				t.Fatal("wrong delivery", actual, id)
			}
		case err := <-done:
			t.Fatal("subscription exited early", err)
		case <-ctx.Done():
			t.Fatal(id, ctx.Err())
		}
		until("FIN", func() bool {
			state := channelStats(t, "http://"+endpoint+"/stats?format=json&topic="+cfg.Topic+"&channel="+cfg.Channel)
			return state.Depth == 0 && state.Active == 0
		})
	}
	deliver(false, "a1")
	nodes(1)
	startNode()
	deliver(true, "b1")
	nodes(2)
	stopNode()
	nodes(1)
	deliver(false, "a2")
	startNode()
	deliver(true, "b2")
	nodes(2)
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Fatal(err, len(got))
	}
	t.Log("lookupd publishers=1,2,1,2 deliveries=a1,b1,a2,b2 one Consume session, depth=0 in_flight=0")
}
