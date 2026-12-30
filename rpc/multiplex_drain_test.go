package rpc

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestMultiplexDrain(t *testing.T) {
	for _, mode := range []string{"write", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, _ := NewMultiplexServer(time.Minute)
				release := make(chan struct{})
				var calls atomic.Int32
				if err := s.Handle("/work", func(ctx context.Context, r MultiplexRequest) (MultiplexResult, error) {
					calls.Add(1)
					select {
					case <-release:
						return MultiplexResult{Value: r.Data}, nil
					case <-ctx.Done():
						return MultiplexResult{}, ctx.Err()
					}
				}); err != nil {
					t.Fatal(err)
				}
				connect := func() net.Conn {
					server, client := net.Pipe()
					go s.serveConn(t.Context(), server, 1, time.Minute)
					return client
				}
				a, b := connect(), connect()
				defer a.Close()
				defer b.Close()
				sendPacket(t, a, 1, `{"id":11,"path":"/work","data":[1]}`)
				sendPacket(t, b, 2, `{"id":22,"path":"/work","data":[2]}`)
				synctest.Wait()
				if calls.Load() != 2 {
					t.Fatal("both calls must be running before drain")
				}

				var wg sync.WaitGroup
				var signals [8]<-chan struct{}
				for i := range signals {
					wg.Go(func() { signals[i] = s.BeginDrain() })
				}
				wg.Wait()
				done := s.BeginDrain()
				for _, ch := range signals {
					if ch == nil || ch != done {
						t.Fatal("concurrent drain returned different signals")
					}
				}
				// Draining takes precedence over a full connection. Heartbeats and
				// validation still work without consuming handler capacity.
				sendPacket(t, a, 3, `{"id":"late","path":"/work","data":[],"context":{"secret":1}}`)
				wantPacket(t, a, 3, `{"id":"late","error":{"code":-32002,"message":"Server draining","data":[]},"context":[]}`)
				sendPacket(t, b, 0, "ping")
				wantPacket(t, b, 0, "pong")
				sendPacket(t, b, 4, `{"id":4,"path":"/work","data":false}`)
				wantPacket(t, b, 4, `{"id":4,"error":{"code":-32602,"message":"Invalid params","data":[]},"context":[]}`)

				close(release)
				wantPacket(t, a, 1, `{"id":11,"result":[1],"context":[]}`)
				// net.Pipe has no buffering. The second handler has returned,
				// but its reply cannot finish writing until b is read or closed.
				synctest.Wait()
				select {
				case <-done:
					t.Fatal("drain completed during a blocked write")
				default:
				}
				if mode == "write" {
					wantPacket(t, b, 2, `{"id":22,"result":[2],"context":[]}`)
				} else {
					b.Close()
				}
				synctest.Wait()
				select {
				case <-done:
				default:
					t.Fatal("completed or abandoned write still counted")
				}
				sendPacket(t, a, 5, `{"id":5,"path":"/work","data":[]}`)
				wantPacket(t, a, 5, `{"id":5,"error":{"code":-32002,"message":"Server draining","data":[]},"context":[]}`)
				if calls.Load() != 2 || s.BeginDrain() != done {
					t.Fatal("admission reopened after completion")
				}
			})
		})
	}

	t.Run("idle and new connection", func(t *testing.T) {
		s, err := NewMultiplexServerWithOptions(time.Second, MultiplexOptions{
			ProtocolErrors: map[int]Error{-32002: {Code: 503, Message: "Offline"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-s.BeginDrain():
		default:
			t.Fatal("idle server should drain immediately")
		}
		conn, _ := multiplexConn(t, s, 1)
		sendPacket(t, conn, 9, `{"id":"new","path":"/missing","data":[]}`)
		wantPacket(t, conn, 9, `{"id":"new","error":{"code":503,"message":"Offline","data":[]},"context":[]}`)
	})
}
