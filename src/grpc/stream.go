package grpc

import (
	"context"
	"errors"
	"net"
	"time"

	g "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// StreamClient is an opt-in interceptor. It uses the unary request ID rules.
// The caller owns the stream deadline and must read to completion or cancel.
func StreamClient(ctx context.Context, desc *g.StreamDesc, cc *g.ClientConn, method string, open g.Streamer, opts ...g.CallOption) (g.ClientStream, error) {
	ctx, err := clientContext(ctx)
	if err != nil {
		return nil, err
	}
	return open(ctx, desc, cc, method, opts...)
}

// StreamServer validates IDs, echoes response headers and protects status
// details. Require a finite transport deadline: wrapping only stream.Context
// in a timeout would not interrupt a blocked RecvMsg or SendMsg.
func StreamServer(maxLifetime time.Duration) g.StreamServerInterceptor {
	return func(srv any, stream g.ServerStream, _ *g.StreamServerInfo, next g.StreamHandler) (err error) {
		defer func() {
			if recover() != nil {
				err = status.Error(codes.Internal, "handler failed")
			}
		}()
		ctx := stream.Context()
		if err := echoRequestID(ctx); err != nil {
			return err
		}
		if deadline, ok := ctx.Deadline(); !ok || maxLifetime <= 0 || time.Until(deadline) > maxLifetime {
			return status.Error(codes.InvalidArgument, "bounded stream deadline required")
		}
		err = next(srv, stream)
		if err == nil {
			err = ctx.Err()
		}
		return publicStatus(err)
	}
}

// Serve runs a dedicated server and owns its listener. Cancellation drains
// existing calls, interrupts transports after grace and joins the handlers.
// Handlers must observe their contexts to make shutdown bounded.
func Serve(ctx context.Context, server *g.Server, listener net.Listener, grace time.Duration) error {
	if ctx == nil || server == nil || listener == nil || grace <= 0 {
		return errors.New("grpc: require context, server, listener and positive grace")
	}
	var serveErr error
	exited := make(chan struct{})
	go func() {
		serveErr = server.Serve(listener)
		close(exited)
	}()
	select {
	case <-exited:
	case <-ctx.Done():
	}
	done := make(chan struct{})
	go func() {
		server.GracefulStop()
		close(done)
	}()
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		server.Stop()
		<-done
	}
	<-exited
	if ctx.Err() != nil && errors.Is(serveErr, g.ErrServerStopped) {
		return nil
	}
	return serveErr
}
