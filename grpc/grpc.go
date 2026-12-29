// Package grpc adds a unary request policy to grpc-go. It returns the native
// grpc-go connection and server so generated service code remains usable.
package grpc

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	g "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const requestHeader = "x-request-id"

var validID = regexp.MustCompile("^[a-zA-Z0-9_.:-]{1,128}$")

// WithRequestID replaces the outgoing request ID without discarding other outgoing
// metadata. An invalid value is rejected by the unary interceptor before dialing.
func WithRequestID(ctx context.Context, id string) context.Context {
	md, _ := metadata.FromOutgoingContext(ctx)
	if md == nil {
		md = metadata.MD{}
	}
	md.Set(requestHeader, id)
	return metadata.NewOutgoingContext(ctx, md)
}

// RequestID retrieves the validated incoming ID inside an RPC handler.
func RequestID(ctx context.Context) string {
	ids := metadata.ValueFromIncomingContext(ctx, requestHeader)
	if len(ids) == 1 && validID.MatchString(ids[0]) {
		return ids[0]
	}
	return ""
}

type ClientConfig struct {
	// Pass credentials.NewTLS or explicitly opt into plaintext on a trusted test network.
	Credentials credentials.TransportCredentials
	Timeout     time.Duration // Unary call budget. Defaults to 3 seconds.
	MaxBytes    int           // Max send and receive message sizes. Defaults to 4 MiB.
}

func limits(t time.Duration, n int) (time.Duration, int, error) {
	if t < 0 || n < 0 || n > 1<<31-1 {
		return 0, 0, errors.New("grpc: invalid timeout or message size")
	}
	if t == 0 {
		t = 3 * time.Second
	}
	if n == 0 {
		n = 4 << 20
	}
	return t, n, nil
}

// NewClient returns a lazy, reusable connection. Its owner must Close it.
// Do not add application retries to an operation without an idempotency contract.
func NewClient(target string, c ClientConfig, opts ...g.DialOption) (*g.ClientConn, error) {
	if strings.TrimSpace(target) == "" || c.Credentials == nil {
		return nil, errors.New("grpc: target and credentials required")
	}
	t, n, e := limits(c.Timeout, c.MaxBytes)
	if e != nil {
		return nil, e
	}
	intercept := func(ctx context.Context, method string, req, reply any, cc *g.ClientConn, invoke g.UnaryInvoker, opts ...g.CallOption) error {
		ctx, err := clientContext(ctx)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, t)
		defer cancel()
		return invoke(ctx, method, req, reply, cc, opts...)
	}
	base := []g.DialOption{g.WithTransportCredentials(c.Credentials), g.WithDefaultCallOptions(g.MaxCallRecvMsgSize(n), g.MaxCallSendMsgSize(n)), g.WithChainUnaryInterceptor(intercept)}
	return g.NewClient(target, append(base, opts...)...)
}

type ServerConfig struct {
	Credentials credentials.TransportCredentials
	Plaintext   bool          // Explicit opt-in for local tests. Mutually exclusive with Credentials.
	Timeout     time.Duration // Cooperative handler deadline, default 3 seconds.
	MaxBytes    int           // Max send and receive message sizes. Defaults to 4 MiB.
}

// NewServer validates request IDs, echoes them in response headers and maps
// unexpected errors/panics to Internal. Return an explicit status for public errors.
func NewServer(c ServerConfig, opts ...g.ServerOption) (*g.Server, error) {
	if (c.Credentials == nil) != c.Plaintext {
		return nil, errors.New("grpc: select credentials or plaintext")
	}
	t, n, e := limits(c.Timeout, c.MaxBytes)
	if e != nil {
		return nil, e
	}
	intercept := func(ctx context.Context, req any, _ *g.UnaryServerInfo, h g.UnaryHandler) (reply any, err error) {
		defer func() {
			if v := recover(); v != nil {
				reply = nil
				err = status.Error(codes.Internal, "handler failed")
			}
		}()
		if err := echoRequestID(ctx); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, t)
		defer cancel()
		reply, err = h(ctx, req)
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			return reply, nil
		}
		return nil, publicStatus(err)
	}
	base := []g.ServerOption{g.ChainUnaryInterceptor(intercept), g.MaxRecvMsgSize(n), g.MaxSendMsgSize(n)}
	if c.Credentials != nil {
		base = append(base, g.Creds(c.Credentials))
	}
	return g.NewServer(append(base, opts...)...), nil
}

func clientContext(ctx context.Context) (context.Context, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if ids := md.Get(requestHeader); len(ids) > 1 || len(ids) == 1 && !validID.MatchString(ids[0]) {
		return nil, status.Error(codes.InvalidArgument, "invalid request id")
	} else if len(ids) == 0 {
		if id := RequestID(ctx); id != "" {
			ctx = WithRequestID(ctx, id)
		}
	}
	return ctx, nil
}

func echoRequestID(ctx context.Context) error {
	if values := metadata.ValueFromIncomingContext(ctx, requestHeader); len(values) > 0 {
		if RequestID(ctx) == "" {
			return status.Error(codes.InvalidArgument, "invalid request id")
		}
		if err := g.SetHeader(ctx, metadata.Pairs(requestHeader, values[0])); err != nil {
			return status.Error(codes.Internal, "header failed")
		}
	}
	return nil
}

func publicStatus(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return status.FromContextError(context.Canceled).Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(context.DeadlineExceeded).Err()
	}
	// Return only the original explicitly supplied status, never wrapper text.
	var typed interface{ GRPCStatus() *status.Status }
	if errors.As(err, &typed) {
		if s := typed.GRPCStatus(); s != nil && s.Code() != codes.OK {
			return s.Err()
		}
	}
	return status.Error(codes.Internal, "handler failed")
}
