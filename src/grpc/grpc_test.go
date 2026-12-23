package grpc_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	hf "github.com/huangdijia/hyperf-go/src/grpc"
	g "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/typepb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestResourcesAndFrames(t *testing.T) {
	var model typepb.Type
	must(t, hf.MapResource(map[string]any{"name": "Order", "fields": []any{map[string]any{"name": "id", "number": 1}}, "sourceContext": nil}, &model))
	if model.Name != "Order" || len(model.Fields) != 1 || model.Fields[0].Name != "id" || model.SourceContext != nil {
		t.Fatal(&model)
	}
	orig := proto.Clone(&model)
	for _, bad := range []any{nil, map[string]any{"name": "overwritten", "unknown": "x"}, map[string]any{"name": "overwritten", "fields": 7}} {
		if hf.MapResource(bad, &model) == nil || !proto.Equal(orig, &model) {
			t.Fatal("partial resource update")
		}
	}
	u := new(wrapperspb.UInt64Value)
	must(t, hf.MapResource(orderID, u))
	if u.Value != 9007199254740993 {
		t.Fatal(u)
	}
	frame, e := hf.Pack(&model)
	must(t, e)
	dst := new(typepb.Type)
	must(t, hf.Unpack(frame, dst, 0))
	if !proto.Equal(orig, dst) {
		t.Fatal("round trip")
	}
	for _, bad := range [][]byte{nil, frame[:4], frame[:len(frame)-1], append(append([]byte(nil), frame...), 0), {1, 0, 0, 0, 0}, {0, 0xff, 0xff, 0xff, 0xff}, {0, 0, 0, 0, 1, 0xff}} {
		if hf.Unpack(bad, dst, 0) == nil || !proto.Equal(orig, dst) {
			t.Fatal("malformed frame accepted or partial update")
		}
	}
	if !errors.Is(hf.Unpack(frame, dst, 1), hf.ErrFrame) {
		t.Fatal("limit ignored")
	}
	empty := new(emptypb.Empty)
	raw, e := hf.Pack(empty)
	must(t, e)
	must(t, hf.Unpack(raw, empty, 0))
	if _, err := hf.Pack((*typepb.Type)(nil)); !errors.Is(err, hf.ErrMessage) {
		t.Fatal("typed nil accepted")
	}
}

func TestUnaryMetadataStatusAndReconnect(t *testing.T) {
	handler := func(ctx context.Context, req any) (any, error) {
		switch req.(*wrapperspb.StringValue).Value {
		case "status":
			return nil, fmt.Errorf("private: %w", status.Error(codes.FailedPrecondition, "wrong version"))
		case "panic":
			panic("private")
		case "error":
			return nil, errors.New("private")
		case "ctx":
			return nil, fmt.Errorf("private: %w", context.Canceled)
		case "echo":
			if len(metadata.ValueFromIncomingContext(ctx, "private")) != 0 {
				return nil, errors.New("incoming private metadata propagated")
			}
			if !reflect.DeepEqual(metadata.ValueFromIncomingContext(ctx, "x-custom"), []string{"keep"}) {
				return nil, errors.New("missing custom metadata")
			}
			if _, ok := ctx.Deadline(); !ok {
				return nil, errors.New("missing deadline")
			}
			return wrapperspb.String(hf.RequestID(ctx)), nil
		}
		return req, nil
	}
	cfg := hf.ServerConfig{Plaintext: true, MaxBytes: 100}
	addr, s := start(t, "127.0.0.1:0", handler, cfg)
	c := dial(t, addr)
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-request-id", "upstream-123", "private", "omit"))
	ctx = metadata.AppendToOutgoingContext(ctx, "x-custom", "keep")
	var head metadata.MD
	out := new(wrapperspb.StringValue)
	must(t, c.Invoke(ctx, path, wrapperspb.String("echo"), out, g.Header(&head)))
	if out.Value != "upstream-123" || !reflect.DeepEqual(head.Get("x-request-id"), []string{out.Value}) {
		t.Fatal(head, out)
	}
	for key, want := range map[string]codes.Code{"status": codes.FailedPrecondition, "panic": codes.Internal, "error": codes.Internal, "ctx": codes.Canceled, strings.Repeat("a", 101): codes.ResourceExhausted} {
		err := c.Invoke(ctx, path, wrapperspb.String(key), out)
		if status.Code(err) != want || strings.Contains(err.Error(), "private") {
			t.Fatalf("%s: %v", key, err)
		}
	}
	for _, bad := range []context.Context{hf.WithRequestID(ctx, "bad id"), metadata.AppendToOutgoingContext(ctx, "x-request-id", "a", "x-request-id", "b")} {
		if status.Code(c.Invoke(bad, path, wrapperspb.String("echo"), out)) != codes.InvalidArgument {
			t.Fatal("accepted invalid id")
		}
	}
	s.Stop()
	// An in-flight call may still see EOF during shutdown. Wait for the
	// documented connection state change instead of retrying an ambiguous call.
	observe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if !c.WaitForStateChange(observe, connectivity.Ready) {
		t.Fatal("client did not observe disconnect")
	}
	start(t, addr, handler, cfg)
	must(t, c.Invoke(hf.WithRequestID(ctx, "current-42"), path, wrapperspb.String("echo"), out, g.WaitForReady(true)))
	if out.Value != "current-42" {
		t.Fatal(out)
	}
	must(t, c.Close())
	if status.Code(c.Invoke(ctx, path, wrapperspb.String("echo"), out)) != codes.Canceled {
		t.Fatal("connection still usable")
	}
	t.Log("request-id propagated and overridden; status mapped; panic redacted; same client reconnected after stop/start")
}

func TestCallBudgetAndCancellation(t *testing.T) {
	stopped := make(chan error, 2)
	addr, _ := start(t, "127.0.0.1:0", func(ctx context.Context, req any) (any, error) {
		if req.(*wrapperspb.StringValue).Value == "ready" {
			return req, nil
		}
		<-ctx.Done()
		stopped <- ctx.Err()
		return nil, ctx.Err()
	}, hf.ServerConfig{Plaintext: true, Timeout: 350 * time.Millisecond})
	c := dial(t, addr)
	out := new(wrapperspb.StringValue)
	must(t, c.Invoke(t.Context(), path, wrapperspb.String("ready"), out))
	for _, budget := range []time.Duration{90 * time.Millisecond, 2 * time.Second} {
		ctx, cancel := context.WithTimeout(t.Context(), budget)
		err := c.Invoke(ctx, path, wrapperspb.String("wait"), out)
		if status.Code(err) != codes.DeadlineExceeded {
			cancel()
			t.Fatalf("deadline lost: %v", err)
		}
		if budget == 2*time.Second && ctx.Err() != nil {
			cancel()
			t.Fatal("server timeout ignored")
		}
		cancel()
		select {
		case e := <-stopped:
			if !errors.Is(e, context.DeadlineExceeded) && !errors.Is(e, context.Canceled) {
				t.Fatal(e)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("handler still running")
		}
	}
	t.Log("caller deadline and server budget both returned status=4; both handlers observed cancellation")
}

func TestInvalidConfig(t *testing.T) {
	if _, e := hf.NewServer(hf.ServerConfig{}); e == nil {
		t.Fatal("implicit plaintext")
	}
	if _, e := hf.NewServer(hf.ServerConfig{Plaintext: true, Credentials: insecure.NewCredentials()}); e == nil {
		t.Fatal("ambiguous transport")
	}
	if _, e := hf.NewClient("target", hf.ClientConfig{}); e == nil {
		t.Fatal("unspecified credentials")
	}
	if _, e := hf.NewClient("target", hf.ClientConfig{Credentials: insecure.NewCredentials(), Timeout: -1}); e == nil {
		t.Fatal("negative budget")
	}
}

// This uses an actual generated grpc-go stub and generated registration helper.
func TestGeneratedService(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	s, err := hf.NewServer(hf.ServerConfig{Plaintext: true})
	must(t, err)
	h := health.NewServer()
	h.SetServingStatus("orders", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(s, h)
	exited := make(chan error, 1)
	go func() { exited <- s.Serve(listener) }()
	defer func() { s.Stop(); <-exited }()
	c := dial(t, listener.Addr().String())
	reply, err := healthpb.NewHealthClient(c).Check(hf.WithRequestID(t.Context(), "health-32"), &healthpb.HealthCheckRequest{Service: "orders"})
	must(t, err)
	if reply.Status != healthpb.HealthCheckResponse_SERVING {
		t.Fatal(reply)
	}
}
