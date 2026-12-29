package redis

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	clusterSeed   = "192.0.2.1:7000"
	clusterTarget = "192.0.2.2:7001"
)

// The seed either owns the key or redirects without executing the command.
// Count actual mutations separately so a valid redirect is never a replay.
type clusterPeer struct {
	redirect string
	drop     int32 // 0 replies normally, -1 loses every reply, N loses reply N.
	seedReqs atomic.Int32
	applied  atomic.Int32
	asking   atomic.Int32
}

func (p *clusterPeer) client(t *testing.T) redis.UniversalClient {
	c := newClusterClient(&redis.ClusterOptions{
		Addrs: []string{clusterSeed}, Protocol: 2, MaxRetries: -1, ContextTimeoutEnabled: true,
		ClusterSlots: func(context.Context) ([]redis.ClusterSlot, error) {
			return []redis.ClusterSlot{{Start: 0, End: 16383, Nodes: []redis.ClusterNode{{Addr: clusterSeed}}}}, nil
		},
		Dialer: func(_ context.Context, _, addr string) (net.Conn, error) {
			client, server := net.Pipe()
			go p.serve(server, addr)
			return client, nil
		},
	})
	t.Cleanup(func() { c.Close() })
	return c
}

func (p *clusterPeer) serve(c net.Conn, addr string) {
	defer c.Close()
	r := bufio.NewReader(c)
	asking := false
	for {
		var n int
		if _, err := fmt.Fscanf(r, "*%d\r\n", &n); err != nil {
			return
		}
		var cmd string
		for i := 0; i < n; i++ {
			var size int
			if _, err := fmt.Fscanf(r, "$%d\r\n", &size); err != nil {
				return
			}
			buf := make([]byte, size+2)
			if _, err := io.ReadFull(r, buf); err != nil {
				return
			}
			if i == 0 {
				cmd = strings.ToLower(string(buf[:size]))
			}
		}
		switch cmd {
		case "hello":
			io.WriteString(c, "-ERR unknown command\r\n")
		case "client", "watch", "unwatch":
			io.WriteString(c, "+OK\r\n")
		case "asking":
			p.asking.Add(1)
			asking = true
			io.WriteString(c, "+OK\r\n")
		case "incr":
			if addr == clusterSeed {
				p.seedReqs.Add(1)
				if p.redirect != "" {
					fmt.Fprintf(c, "-%s 14192 %s\r\n", p.redirect, clusterTarget)
					continue
				}
			} else if addr != clusterTarget || (p.redirect == "ASK" && !asking) {
				io.WriteString(c, "-ERR wrong target or missing ASKING\r\n")
				continue
			}
			asking = false
			value := p.applied.Add(1)
			if p.drop == -1 || p.drop == value {
				// A zero-byte net.Pipe write waits for Read. Closing earlier
				// can fail SetReadDeadline with ErrClosedPipe instead of EOF.
				c.Write(nil)
				return
			}
			fmt.Fprintf(c, ":%d\r\n", value)
		default:
			io.WriteString(c, "-ERR unsupported command\r\n")
		}
	}
}

func TestClusterNoRetry(t *testing.T) {
	for _, tc := range []struct {
		name, redirect string
		drop, asking   int32
	}{
		{"lost-first", "", 1, 0},
		{"lost-all", "", -1, 0},
		{"moved", "MOVED", 0, 0},
		{"ask", "ASK", 0, 1},
		{"moved-lost-reply", "MOVED", 1, 0},
		{"ask-lost-reply", "ASK", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &clusterPeer{redirect: tc.redirect, drop: tc.drop}
			c := p.client(t)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			value, err := c.Incr(ctx, "demo:counter").Result()
			if p.seedReqs.Load() != 1 || p.applied.Load() != 1 || p.asking.Load() != tc.asking {
				t.Errorf("seed requests=%d, executions=%d, ASKING=%d", p.seedReqs.Load(), p.applied.Load(), p.asking.Load())
			}
			if tc.drop != 0 {
				if !errors.Is(err, io.EOF) {
					t.Errorf("lost reply returned (%d, %v), want EOF", value, err)
				}
			} else if err != nil || value != 1 {
				t.Errorf("redirect returned (%d, %v), want (1, nil)", value, err)
			}
		})
	}
}

func TestClusterNoRetryPartialPipeline(t *testing.T) {
	p := &clusterPeer{drop: 2}
	c := p.client(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	pipe := c.Pipeline()
	first := pipe.Incr(ctx, "demo:counter")
	second := pipe.Incr(ctx, "demo:counter")
	_, err := pipe.Exec(ctx)
	if p.applied.Load() != 2 || first.Err() != nil || first.Val() != 1 ||
		!errors.Is(err, io.EOF) || !errors.Is(second.Err(), io.EOF) {
		t.Fatalf("executions=%d, first=%v, second=%v, pipeline error=%v", p.applied.Load(), first, second, err)
	}
}

func TestClusterPipelineRedirect(t *testing.T) {
	for _, kind := range []string{"MOVED", "ASK"} {
		for _, drop := range []int32{0, 1} {
			t.Run(fmt.Sprintf("%s/drop=%d", kind, drop), func(t *testing.T) {
				p := &clusterPeer{redirect: kind, drop: drop}
				c := p.client(t)
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				pipe := c.Pipeline()
				cmd := pipe.Incr(ctx, "demo:counter")
				_, err := pipe.Exec(ctx)
				if p.applied.Load() != 1 || p.seedReqs.Load() != 1 || (drop == 0 && (err != nil || cmd.Val() != 1)) || (drop != 0 && !errors.Is(err, io.EOF)) {
					t.Fatalf("requests=%d executions=%d cmd=%v err=%v", p.seedReqs.Load(), p.applied.Load(), cmd, err)
				}
			})
		}
	}
}

func TestClusterWatchNoReplay(t *testing.T) {
	p := &clusterPeer{drop: 1}
	c := p.client(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	calls := 0
	err := c.Watch(ctx, func(tx *redis.Tx) error {
		calls++
		return tx.Incr(ctx, "demo:counter").Err()
	}, "demo:counter")
	if !errors.Is(err, io.EOF) || calls != 1 || p.applied.Load() != 1 {
		t.Fatalf("calls=%d executions=%d err=%v", calls, p.applied.Load(), err)
	}
}
