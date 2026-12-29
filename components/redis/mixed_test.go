package redis

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// MOVED queues a for the target. A later EOF on b makes go-redis requeue
// the entire seed batch. With fresh slots that duplicates a on the target.
// With stale slots both nodes can race to modify the same command.
func TestClusterPipelineMixedReply(t *testing.T) {
	for _, kind := range []string{"MOVED", "ASK"} {
		for _, refresh := range []bool{false, true} {
			if refresh && kind == "ASK" {
				continue
			}
			t.Run(fmt.Sprintf("%s/refresh=%t", kind, refresh), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				const seed, target = "192.0.2.1:7000", "192.0.2.2:7001"
				var client *noRetryCluster
				var loads, appliedA, appliedB atomic.Int32
				serve := func(c net.Conn, addr string) {
					defer c.Close()
					r := bufio.NewReader(c)
					asking := false
					for {
						var n, size int
						var cmd, key string
						if _, err := fmt.Fscanf(r, "*%d\r\n$%d\r\n%s\r\n", &n, &size, &cmd); err != nil {
							return
						}
						if n == 1 && cmd == "asking" && addr == target {
							asking = true
							io.WriteString(c, "+OK\r\n")
							continue
						}
						if _, err := fmt.Fscanf(r, "$%d\r\n%s\r\n", &size, &key); err != nil {
							return
						}
						switch {
						case cmd == "hello":
							io.WriteString(c, "-ERR unknown command\r\n")
						case key == "a" && addr == seed:
							fmt.Fprintf(c, "-%s 15495 %s\r\n", kind, target)
						case key == "a" && addr == target && (kind == "MOVED" || asking):
							asking = false
							fmt.Fprintf(c, ":%d\r\n", appliedA.Add(1))
						case key == "b" && addr == seed:
							appliedB.Add(1)
							// Ensure the refreshed map is published before the EOF.
							for refresh && ctx.Err() == nil {
								node, err := client.MasterForKey(ctx, "a")
								if err == nil && node.Options().Addr == target {
									break
								}
								time.Sleep(time.Millisecond)
							}
							c.Write(nil)
							return
						default:
							io.WriteString(c, "-ERR unexpected command or node\r\n")
						}
					}
				}
				client = newClusterClient(&redis.ClusterOptions{
					Addrs: []string{seed}, Protocol: 2, DisableIdentity: true, MaxRetries: -1, ContextTimeoutEnabled: true,
					ClusterSlots: func(context.Context) ([]redis.ClusterSlot, error) {
						// b hashes to 3300, a to 15495.
						high := seed
						if loads.Add(1) > 1 && refresh {
							high = target
						}
						return []redis.ClusterSlot{
							{Start: 0, End: 8191, Nodes: []redis.ClusterNode{{Addr: seed}}},
							{Start: 8192, End: 16383, Nodes: []redis.ClusterNode{{Addr: high}}},
						}, nil
					},
					Dialer: func(_ context.Context, _, addr string) (net.Conn, error) {
						cl, sv := net.Pipe()
						go serve(sv, addr)
						return cl, nil
					},
				}).(*noRetryCluster)
				defer client.Close()
				pipe := client.Pipeline()
				a := pipe.Incr(ctx, "a")
				b := pipe.Incr(ctx, "b")
				_, err := pipe.Exec(ctx)
				if appliedA.Load() != 1 || appliedB.Load() != 1 || a.Err() != nil || a.Val() != 1 || !errors.Is(b.Err(), io.EOF) || !errors.Is(err, io.EOF) {
					t.Fatalf("executions a=%d b=%d, replies a=%v b=%v, pipeline=%v", appliedA.Load(), appliedB.Load(), a, b, err)
				}
			})
		}
	}
}
