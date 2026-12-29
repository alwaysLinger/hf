package rpc

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hyperf/hf/invocation"
	"github.com/hyperf/hf/protocol"
)

func multiplexConn(t *testing.T, s *MultiplexServer, limit int) (net.Conn, context.CancelFunc) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.ServeTCP(ctx, ln, 2, limit, 5*time.Second) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("multiplex server did not stop")
		}
	})
	conn, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err = conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return conn, cancel
}

func sendPacket(t *testing.T, conn net.Conn, channel uint32, body string) {
	t.Helper()
	if err := protocol.WritePacket(conn, channel, []byte(body)); err != nil {
		t.Fatal(err)
	}
}

func wantPacket(t *testing.T, conn net.Conn, channel uint32, want string) {
	t.Helper()
	id, got, err := protocol.ReadPacket(conn)
	if err != nil || id != channel || string(got) != want {
		t.Fatalf("channel %d body %.512s err %v, want channel %d body %s", id, got, err, channel, want)
	}
}

func TestMultiplexConfiguration(t *testing.T) {
	if _, err := NewMultiplexServer(0); err == nil {
		t.Fatal("missing timeout accepted")
	}
	s, _ := NewMultiplexServer(time.Second)
	h := func(context.Context, MultiplexRequest) (MultiplexResult, error) { return MultiplexResult{}, nil }
	if s.Handle("", h) == nil || s.Handle("/test", nil) == nil || s.Handle("/test", h) != nil || s.Handle("/test", h) == nil {
		t.Fatal("invalid or duplicate route accepted")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for _, limits := range [][2]int{{0, 1}, {1, 0}} {
		if err := s.ServeTCP(ctx, ln, limits[0], limits[1], time.Second); err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("invalid limits accepted", limits)
		}
	}
}

func TestMultiplexServer(t *testing.T) {
	s, err := NewMultiplexServer(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	if err := s.Handle("/slow", func(ctx context.Context, req MultiplexRequest) (MultiplexResult, error) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return MultiplexResult{Value: req.Data}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Handle("/example/echo", func(ctx context.Context, req MultiplexRequest) (MultiplexResult, error) {
		info, ok := invocation.Current(ctx)
		if !ok || info.Kind != invocation.RPC || info.Name != req.Path || string(req.ID) != `"req-1"` || string(req.Extra) != "[]" {
			t.Error("missing invocation or changed request", info, req)
		}
		var args []string
		if json.Unmarshal(req.Data, &args) != nil || len(args) != 1 {
			return MultiplexResult{}, &Error{Code: InvalidParams, Message: "Bad arguments"}
		}
		return MultiplexResult{Value: args[0], Context: req.Context}, nil
	}); err != nil {
		t.Fatal(err)
	}
	conn, _ := multiplexConn(t, s, 2)
	sendPacket(t, conn, 0, "ping")
	wantPacket(t, conn, 0, "pong")
	sendPacket(t, conn, 42, `{"id":9007199254740993,"path":"/slow","data":{"a":1}}`)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("slow call not started")
	}
	var frame bytes.Buffer
	if err := protocol.WritePacket(&frame, 7, []byte(`{"id":"req-1","path":"/example/echo","data":["hello"],"extra":[],"context":{"key":"value"}}`)); err != nil {
		t.Fatal(err)
	}
	for _, b := range frame.Bytes() {
		if _, err := conn.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	wantPacket(t, conn, 7, `{"id":"req-1","result":"hello","context":{"key":"value"}}`)
	close(release)
	wantPacket(t, conn, 42, `{"id":9007199254740993,"result":{"a":1},"context":[]}`)
}

func TestMultiplexConcurrentWrites(t *testing.T) {
	const count = 12
	payload := strings.Repeat("x", 32<<10)
	ready := make(chan struct{}, count)
	release := make(chan struct{})
	s, _ := NewMultiplexServer(5 * time.Second)
	s.Handle("/echo", func(ctx context.Context, req MultiplexRequest) (MultiplexResult, error) {
		ready <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return MultiplexResult{Value: payload}, nil
	})
	conn, _ := multiplexConn(t, s, count)
	want := make(map[uint32]string)
	for i := range count {
		channel := uint32(i + 11)
		sendPacket(t, conn, channel, fmt.Sprintf(`{"id":%d,"path":"/echo","data":[]}`, i))
		want[channel] = fmt.Sprintf(`{"id":%d,"result":"%s","context":[]}`, i, payload)
	}
	for range count {
		select {
		case <-ready:
		case <-time.After(time.Second):
			t.Fatal("handlers not running concurrently")
		}
	}
	sendPacket(t, conn, 99, `{"id":"busy","path":"/echo","data":[]}`)
	wantPacket(t, conn, 99, `{"id":"busy","error":{"code":-32000,"message":"Server busy","data":[]},"context":[]}`)
	sendPacket(t, conn, 0, "ping")
	wantPacket(t, conn, 0, "pong")
	close(release)
	for range count {
		channel, body, err := protocol.ReadPacket(conn)
		if err != nil || want[channel] == "" || string(body) != want[channel] {
			t.Fatalf("mixed or repeated reply on %d: %.128s %v", channel, body, err)
		}
		delete(want, channel)
	}
}

func TestMultiplexDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := NewMultiplexServer(time.Second)
		s.Handle("/wait", func(ctx context.Context, _ MultiplexRequest) (MultiplexResult, error) {
			<-ctx.Done()
			return MultiplexResult{}, ctx.Err()
		})
		server, client := net.Pipe()
		defer client.Close()
		go s.serveConn(t.Context(), server, 1, 5*time.Second)
		sendPacket(t, client, 6, `{"id":1,"path":"/wait","data":[]}`)
		wantPacket(t, client, 6, `{"id":1,"error":{"code":-32001,"message":"Deadline exceeded","data":[]},"context":[]}`)
	})
}

func TestMultiplexErrors(t *testing.T) {
	s, _ := NewMultiplexServer(5 * time.Second)
	s.Handle("/test", func(ctx context.Context, req MultiplexRequest) (MultiplexResult, error) {
		switch string(req.Data) {
		case "[1]":
			panic("private")
		case "[2]":
			return MultiplexResult{}, errors.New("private")
		case "[3]":
			return MultiplexResult{}, &Error{Code: 404, Message: "Missing", Data: json.RawMessage(`{"reason":"absent"}`)}
		case "[4]":
			return MultiplexResult{Value: strings.Repeat("x", MaxBytes)}, nil
		case "[5]":
			return MultiplexResult{Context: json.RawMessage(`"invalid"`)}, nil
		case "[6]":
			return MultiplexResult{}, &Error{Code: 1, Message: "private", Data: json.RawMessage(`1`)}
		case "[7]":
			return MultiplexResult{}, &Error{Code: 1, Message: "private", Data: json.RawMessage(strings.Repeat("[", 510) + strings.Repeat("]", 510))}
		case "[8]":
			return MultiplexResult{Context: json.RawMessage(`["\ud800"]`)}, nil
		case "[9]":
			return MultiplexResult{Value: json.RawMessage(`"\udc00"`)}, nil
		}
		return MultiplexResult{}, nil
	})
	conn, _ := multiplexConn(t, s, 4)
	for i, tc := range []struct {
		input, id string
		code      int
	}{
		{`{`, "null", ParseError},
		{`{"id":1,"id":2,"path":"/test","data":[]}`, "null", InvalidRequest},
		{`{"id":1,"path":"/missing","data":[]}`, "1", MethodNotFound},
		{`{"id":2,"path":"/test","data":"oops"}`, "2", InvalidParams},
		{`{"id":3,"path":"/test","data":[],"context":false}`, "3", InvalidParams},
		{`{"id":4,"path":"/test","data":[],"extra":0}`, "4", InvalidParams},
		{`{"id":"a","path":"/test","data":[1]}`, `"a"`, InternalError},
		{`{"id":"b","path":"/test","data":[2]}`, `"b"`, InternalError},
		{`{"id":4,"path":"/test","data":[4]}`, "4", InternalError},
		{`{"id":5,"path":"/test","data":[5]}`, "5", InternalError},
		{`{"id":6,"path":"/test","data":[6]}`, "6", InternalError},
		{`{"id":7,"path":"/test","data":[7]}`, "7", InternalError},
		{`{"id":8,"path":"/test","data":[8]}`, "8", InternalError},
		{`{"id":9,"path":"/test","data":[9]}`, "9", InternalError},
		{`{"id":"\udc00","path":"/test","data":[]}`, "null", InvalidRequest},
	} {
		sendPacket(t, conn, uint32(i+1), tc.input)
		channel, body, err := protocol.ReadPacket(conn)
		var r struct {
			ID, Result, Context json.RawMessage
			Error               Error
		}
		if err != nil || channel != uint32(i+1) || json.Unmarshal(body, &r) != nil ||
			string(r.ID) != tc.id || r.Result != nil || string(r.Context) != "[]" ||
			r.Error.Code != tc.code || r.Error.Message == "" || string(r.Error.Data) != "[]" ||
			bytes.Contains(body, []byte("private")) {
			t.Fatalf("%s: channel %d %.512s %v", tc.input, channel, body, err)
		}
	}
	sendPacket(t, conn, 20, `{"id":1,"path":"/test","data":[3]}`)
	wantPacket(t, conn, 20, `{"id":1,"error":{"code":404,"message":"Missing","data":{"reason":"absent"}},"context":[]}`)
	sendPacket(t, conn, 21, `{"id":null,"path":"/test","data":[],"extra":null,"context":{"key":"private"}}`)
	wantPacket(t, conn, 21, `{"id":null,"result":null,"context":[]}`)

	// Two enclosing objects count toward PHP's depth limit. Brackets in
	// strings, literal backslashes and valid UTF-16 pairs must round-trip.
	data := strings.Repeat("[", 509) + `"\"[[\\ud800\uD83D\ude00"` + strings.Repeat("]", 509)
	reply := multiplexReply{Failure: &Error{Code: 404, Message: "Missing", Data: json.RawMessage(data)}}
	if !bytes.Contains(reply.encode(), []byte(data)) {
		t.Fatal("lost valid error data at PHP's depth boundary")
	}
}

func TestMultiplexCancellation(t *testing.T) {
	for _, mode := range []string{"disconnect", "shutdown", "oversize", "invalid-heartbeat"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := NewMultiplexServer(time.Minute)
			started, stopped := make(chan struct{}), make(chan error, 1)
			s.Handle("/wait", func(ctx context.Context, _ MultiplexRequest) (MultiplexResult, error) {
				close(started)
				<-ctx.Done()
				stopped <- ctx.Err()
				return MultiplexResult{}, ctx.Err()
			})
			conn, cancel := multiplexConn(t, s, 1)
			sendPacket(t, conn, 1, `{"id":1,"path":"/wait","data":[]}`)
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("handler not started")
			}
			switch mode {
			case "disconnect":
				conn.Close()
			case "shutdown":
				cancel()
			case "oversize":
				if _, err := conn.Write(binary.BigEndian.AppendUint32(nil, protocol.MaxFrame+1)); err != nil {
					t.Fatal(err)
				}
			case "invalid-heartbeat":
				sendPacket(t, conn, 0, "echo")
			}
			select {
			case err := <-stopped:
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("handler not canceled")
			}
			if mode != "disconnect" {
				if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
					t.Fatalf("expected closed connection: %v", err)
				}
			}
		})
	}
}

// A client may issue its next call immediately after consuming a reply,
// before the server goroutine that wrote the frame runs again.
func TestMultiplexSequentialAtLimit(t *testing.T) {
	s, _ := NewMultiplexServer(time.Second)
	s.Handle("/ok", func(context.Context, MultiplexRequest) (MultiplexResult, error) {
		return MultiplexResult{Value: true}, nil
	})
	server, client := net.Pipe()
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	go s.serveConn(t.Context(), server, 1, 5*time.Second)
	for channel := uint32(1); channel <= 100; channel++ {
		sendPacket(t, client, channel, `{"id":1,"path":"/ok","data":[]}`)
		wantPacket(t, client, channel, `{"id":1,"result":true,"context":[]}`)
	}
}
