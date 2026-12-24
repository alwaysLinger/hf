package grpc_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	hf "github.com/hyperf/hyperf-go/src/grpc"
	g "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	pb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// Use a generated server-streaming service independent of the checkout contract.
type watchService struct {
	pb.UnimplementedHealthServer
	release chan struct{}
	exited  chan error
}

func (w *watchService) Watch(req *pb.HealthCheckRequest, stream g.ServerStreamingServer[pb.HealthCheckResponse]) error {
	switch req.Service {
	case "panic":
		panic("private panic")
	case "error":
		return errors.New("private database details")
	case "deadline":
		return context.DeadlineExceeded
	case "cancel":
		return context.Canceled
	case "wrapped":
		return fmt.Errorf("private details: %w", status.Error(codes.Aborted, "conflict"))
	}
	ctx := stream.Context()
	if hf.RequestID(ctx) != "request-13" || len(metadata.ValueFromIncomingContext(ctx, "private")) != 0 {
		return errors.New("bad request metadata")
	}
	if err := stream.Send(&pb.HealthCheckResponse{Status: pb.HealthCheckResponse_SERVING}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
	case <-w.release:
	}
	w.exited <- ctx.Err()
	return ctx.Err()
}

type observedListener struct {
	net.Listener
	closed chan struct{}
}

func (l *observedListener) Close() error {
	err := l.Listener.Close()
	close(l.closed)
	return err
}

func setupWatch(t *testing.T, grace time.Duration) (pb.HealthClient, *watchService, <-chan struct{}, context.CancelFunc) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	must(t, err)
	server, err := hf.NewServer(hf.ServerConfig{Plaintext: true}, g.ChainStreamInterceptor(hf.StreamServer(12*time.Second)))
	must(t, err)
	watch := &watchService{release: make(chan struct{}), exited: make(chan error, 1)}
	pb.RegisterHealthServer(server, watch)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	listener := &observedListener{ln, make(chan struct{})}
	go func() { done <- hf.Serve(ctx, server, listener, grace) }()
	t.Cleanup(func() { stop(); must(t, <-done) })
	c, err := hf.NewClient("passthrough:///"+ln.Addr().String(), hf.ClientConfig{Credentials: insecure.NewCredentials()}, g.WithChainStreamInterceptor(hf.StreamClient))
	must(t, err)
	t.Cleanup(func() { c.Close() })
	return pb.NewHealthClient(c), watch, listener.closed, stop
}

func TestM13StreamControls(t *testing.T) {
	client, service, _, _ := setupWatch(t, time.Second)
	call := func(ctx context.Context, name string, want codes.Code) {
		t.Helper()
		stream, err := client.Watch(ctx, &pb.HealthCheckRequest{Service: name})
		if err == nil {
			_, err = stream.Recv()
		}
		if status.Code(err) != want || strings.Contains(err.Error(), "private") {
			t.Fatalf("%q: wanted %v, got %v", name, want, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	call(t.Context(), "panic", codes.InvalidArgument)
	long, cancelLong := context.WithTimeout(t.Context(), time.Minute)
	defer cancelLong()
	call(long, "panic", codes.InvalidArgument)
	call(hf.WithRequestID(ctx, "bad id"), "panic", codes.InvalidArgument)
	call(metadata.AppendToOutgoingContext(ctx, "x-request-id", "one", "x-request-id", "two"), "panic", codes.InvalidArgument)
	call(ctx, "panic", codes.Internal)
	call(ctx, "error", codes.Internal)
	call(ctx, "wrapped", codes.Aborted)
	// Check each handler error mapping while the transport is still live.
	call(ctx, "deadline", codes.DeadlineExceeded)
	call(ctx, "cancel", codes.Canceled)
	short, stop := context.WithTimeout(hf.WithRequestID(ctx, "request-13"), 500*time.Millisecond)
	defer stop()
	stream, err := client.Watch(short, &pb.HealthCheckRequest{})
	must(t, err)
	_, err = stream.Recv()
	must(t, err)
	// During a real timeout the peer can observe cancellation and close
	// the stream before the client delivers its local deadline status.
	// Reject early termination and require the deadline on the caller.
	deadline, _ := short.Deadline()
	_, err = stream.Recv()
	code := status.Code(err)
	if time.Now().Before(deadline) || (code != codes.DeadlineExceeded && code != codes.Canceled) {
		t.Fatalf("unexpected stream termination: %v", err)
	}
	select {
	case <-short.Done():
		if !errors.Is(short.Err(), context.DeadlineExceeded) || ctx.Err() != nil {
			t.Fatalf("short deadline: %v, parent: %v", short.Err(), ctx.Err())
		}
	case <-ctx.Done():
		t.Fatal("missing client deadline")
	}
	select {
	case err = <-service.exited:
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("deadline did not interrupt handler")
	}
	t.Log("stream request IDs, required deadlines, public statuses, panic redaction and handler cancellation verified")
}

func TestM13StreamDrain(t *testing.T) {
	for _, mode := range []string{"graceful", "forced"} {
		t.Run(mode, func(t *testing.T) {
			grace := 3 * time.Second
			if mode == "forced" {
				grace = 150 * time.Millisecond
			}
			client, service, closed, stop := setupWatch(t, grace)
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			ctx = metadata.NewIncomingContext(ctx, metadata.Pairs("x-request-id", "request-13", "private", "omit"))
			stream, err := client.Watch(ctx, &pb.HealthCheckRequest{})
			must(t, err)
			_, err = stream.Recv()
			must(t, err)
			header, err := stream.Header()
			must(t, err)
			if !slices.Equal(header.Get("x-request-id"), []string{"request-13"}) {
				t.Fatal(header)
			}
			stop()
			select {
			case <-closed:
			case <-ctx.Done():
				t.Fatal("listener left open")
			}
			if mode == "graceful" {
				close(service.release)
			}
			_, terminal := stream.Recv()
			select {
			case err := <-service.exited:
				if mode == "graceful" {
					if err != nil || !errors.Is(terminal, io.EOF) {
						t.Fatal(err, terminal)
					}
				} else if !errors.Is(err, context.Canceled) || terminal == nil || errors.Is(terminal, io.EOF) || ctx.Err() != nil {
					t.Fatal(err, terminal)
				}
			case <-ctx.Done():
				t.Fatal("stream did not exit after stop")
			}
		})
	}
}

func TestM13ServeFailure(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	must(t, err)
	server, err := hf.NewServer(hf.ServerConfig{Plaintext: true})
	must(t, err)
	if err = hf.Serve(t.Context(), server, ln, 0); err == nil {
		t.Fatal("invalid grace accepted")
	}
	must(t, ln.Close())
	if err = hf.Serve(t.Context(), server, ln, time.Second); !errors.Is(err, net.ErrClosed) {
		t.Fatal("listener error lost", err)
	}
}
