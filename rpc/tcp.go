package rpc

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/hyperf/hf/protocol"
)

// ServeTCP accepts Hyperf's length-prefixed JSON-RPC protocol. The listener
// belongs to the server. Requests are sequential within a connection.
func (s *Server) ServeTCP(parent context.Context, ln net.Listener, limit int, idle time.Duration) error {
	return serveTCP(parent, ln, limit, idle, func(ctx context.Context, conn net.Conn) {
		for ctx.Err() == nil {
			if conn.SetReadDeadline(time.Now().Add(idle)) != nil {
				return
			}
			body, e := protocol.Read(conn)
			if e != nil {
				return
			}
			reply := s.Respond(ctx, body)
			if conn.SetWriteDeadline(time.Now().Add(idle)) != nil || protocol.Write(conn, reply) != nil {
				return
			}
		}
	})
}

func serveTCP(parent context.Context, ln net.Listener, limit int, idle time.Duration, serve func(context.Context, net.Conn)) error {
	if ln == nil || limit < 1 || idle <= 0 {
		return errors.New("rpc: listener, capacity and idle timeout required")
	}
	ctx, cancel := context.WithCancel(parent)
	slots := make(chan struct{}, limit)
	var wg sync.WaitGroup
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer func() { stop(); cancel(); ln.Close(); wg.Wait() }()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case slots <- struct{}{}:
		}
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		wg.Go(func() {
			defer func() { <-slots }()
			defer conn.Close()
			interrupt := context.AfterFunc(ctx, func() { conn.Close() })
			defer interrupt()
			serve(ctx, conn)
		})
	}
}

// Exchange performs one call over an exclusively borrowed connection.
// Close the connection after any error, since reads may have partially completed.
func Exchange(ctx context.Context, conn net.Conn, b []byte) ([]byte, error) {
	if conn == nil {
		return nil, io.ErrClosedPipe
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()); close(done) })
	defer func() {
		if !stop() {
			<-done
		}
		_ = conn.SetDeadline(time.Time{})
	}()
	if err := protocol.Write(conn, b); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	reply, err := protocol.Read(conn)
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return reply, err
}
