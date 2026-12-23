package rpc

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestTCPReconnect(t *testing.T) {
	s := fixture(t)
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.ServeTCP(ctx, ln, 2, time.Second) }()
	for range 2 {
		conn, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		b, err := Exchange(ctx, conn, []byte(`{"jsonrpc":"2.0","method":"/echo","id":1,"params":[1]}`))
		conn.Close()
		fields, parse := Object(b)
		if err != nil || parse != nil || string(fields["result"]) != "[1]" {
			t.Fatal(string(b), err)
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestTCPReadTimeout(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Millisecond)
	defer cancel()
	go func() { var buf [5]byte; b.Read(buf[:4]); b.Read(buf[4:]) }()
	if _, e := Exchange(ctx, a, []byte("x")); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
}
