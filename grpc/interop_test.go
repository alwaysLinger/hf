package grpc_test

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	hf "github.com/hyperf/hf/grpc"
	g "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const orderID = "9007199254740993"
const path = "/grpc.Order/Find"

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func start(t *testing.T, addr string, fn g.UnaryHandler, cfg hf.ServerConfig) (string, *g.Server) {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	must(t, err)
	s, err := hf.NewServer(cfg)
	must(t, err)
	s.RegisterService(&g.ServiceDesc{ServiceName: "grpc.Order", HandlerType: (*interface{})(nil),
		Methods: []g.MethodDesc{{MethodName: "Find", Handler: func(srv any, ctx context.Context, dec func(any) error, interceptor g.UnaryServerInterceptor) (any, error) {
			req := new(wrapperspb.StringValue)
			if e := dec(req); e != nil {
				return nil, e
			}
			if interceptor == nil {
				return nil, errors.New("missing unary policy")
			}
			return interceptor(ctx, req, &g.UnaryServerInfo{Server: srv, FullMethod: path}, fn)
		}}}}, struct{}{})
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	t.Cleanup(func() {
		s.Stop()
		if err := <-done; err != nil && !errors.Is(err, g.ErrServerStopped) {
			t.Error(err)
		}
	})
	return ln.Addr().String(), s
}

func dial(t *testing.T, addr string) *g.ClientConn {
	t.Helper()
	c, e := hf.NewClient("passthrough:///"+addr, hf.ClientConfig{Credentials: insecure.NewCredentials()})
	must(t, e)
	t.Cleanup(func() { c.Close() })
	return c
}

func phpctx(t *testing.T) (context.Context, string) {
	t.Helper()
	path := os.Getenv("M5_GRPC_PHP")
	if path == "" {
		t.Skip("use .github/checks/services/grpc-interop.sh for live Hyperf")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx, path
}

func TestHyperfFrame(t *testing.T) {
	ctx, php := phpctx(t)
	cmd := exec.CommandContext(ctx, php, "testdata/peer.php", "frame")
	cmd.Stderr = os.Stderr
	raw, e := cmd.Output()
	must(t, e)
	var got []any
	must(t, json.Unmarshal(raw, &got))
	msg := new(wrapperspb.StringValue)
	must(t, hf.MapResource(orderID, msg))
	p, e := hf.Pack(msg)
	must(t, e)
	if len(got) != 5 || got[0] != path || got[1] != hex.EncodeToString(p) || got[2] != true {
		t.Fatalf("frame mismatch: %s", raw)
	}
	encoded := hex.EncodeToString(p)
	p[4] = 1
	if !errors.Is(hf.Unpack(p, msg, 0), hf.ErrFrame) {
		t.Fatal("length mismatch accepted")
	}
	t.Logf("PHP %v Swoole %v GrpcResource -> %s identical frame=%s. Declared length mismatch: Hyperf unpack ignored, Go rejected", got[3], got[4], path, encoded)
}

func TestHyperfCallsGo(t *testing.T) {
	ctx, php := phpctx(t)
	expired := make(chan error, 1)
	addr, _ := start(t, "127.0.0.1:0", func(ctx context.Context, req any) (any, error) {
		if hf.RequestID(ctx) != "php-grpc-42" {
			return nil, status.Error(codes.InvalidArgument, "request id")
		}
		if req.(*wrapperspb.StringValue).GetValue() == "wait" {
			child, stop := context.WithTimeout(ctx, 80*time.Millisecond)
			defer stop()
			<-child.Done()
			return nil, child.Err()
		}
		if req.(*wrapperspb.StringValue).GetValue() == "expire" {
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) > time.Second {
				return nil, status.Error(codes.Internal, "missing deadline")
			}
			<-ctx.Done()
			// Force the transport deadline to win before response trailers.
			early := time.Now().Before(deadline)
			time.Sleep(100 * time.Millisecond)
			if early {
				expired <- errors.New("canceled before transport deadline")
			} else {
				expired <- ctx.Err()
			}
			return nil, ctx.Err()
		}
		if req.(*wrapperspb.StringValue).GetValue() == "missing" {
			return nil, status.Error(codes.NotFound, "missing")
		}
		return req, nil
	}, hf.ServerConfig{Plaintext: true})
	cmd := exec.CommandContext(ctx, php, "testdata/peer.php", "call", addr)
	cmd.Stderr = os.Stderr
	p, e := cmd.Output()
	if e != nil {
		t.Fatalf("php: %v %s", e, p)
	}
	var got [][]any
	must(t, json.Unmarshal(p, &got))
	want := [][]any{{orderID, float64(0), "php-grpc-42", float64(1)}, {nil, float64(5), "php-grpc-42", float64(3)}, {nil, float64(4), "php-grpc-42", float64(5)}}
	if len(got) != 4 || !reflect.DeepEqual(got[:3], want) {
		t.Fatalf("unexpected PHP response: %s", p)
	}
	select {
	case e := <-expired:
		// A simultaneous HTTP/2 reset may cancel the context before the timer fires.
		if !errors.Is(e, context.DeadlineExceeded) && !errors.Is(e, context.Canceled) {
			t.Fatal(e)
		}
	case <-ctx.Done():
		t.Fatal("server did not observe client deadline")
	}
	// Swoole exposes RST_STREAM(CANCEL) as errCode 8, not grpc-status 8.
	if !reflect.DeepEqual(got[3], []any{float64(8), float64(-3), float64(8), nil}) {
		t.Fatalf("unexpected transport reset: %s", p)
	}
	t.Logf("Hyperf BaseClient -> grpc-go [id,status,request-id,stream] + reset [UnaryCall code,http status,errCode,grpc-status]: %s", strings.TrimSpace(string(p)))
}

func TestGoCallsHyperf(t *testing.T) {
	ctx, php := phpctx(t)
	cmd := exec.CommandContext(ctx, php, "testdata/peer.php", "serve")
	cmd.Stderr = os.Stderr
	pipe, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	r := bufio.NewReader(pipe)
	raw, err := r.ReadString('\n')
	must(t, err)
	var port int
	if err := json.Unmarshal([]byte(raw), &port); err != nil || port < 1 || port > 65535 {
		t.Fatalf("invalid port %q", raw)
	}
	c := dial(t, fmt.Sprintf("127.0.0.1:%d", port))
	ctx = hf.WithRequestID(ctx, "go-grpc-42")
	for _, key := range []string{orderID, "missing"} {
		var md metadata.MD
		dst := new(wrapperspb.StringValue)
		err := c.Invoke(ctx, path, wrapperspb.String(key), dst, g.Header(&md))
		if !reflect.DeepEqual(md.Get("x-has-budget"), []string{"yes"}) || !reflect.DeepEqual(md.Get("x-request-id"), []string{"go-grpc-42"}) {
			t.Fatalf("metadata=%v err=%v", md, err)
		}
		if key == orderID {
			must(t, err)
			if dst.Value != orderID {
				t.Fatal(dst)
			}
		} else if status.Code(err) != codes.NotFound {
			t.Fatal(err)
		}
		t.Logf("grpc-go -> Hyperf CoreMiddleware + ResponseEmitter id=%s status=%d request-id=go-grpc-42", key, status.Code(err))
	}
	short, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	if status.Code(c.Invoke(short, path, wrapperspb.String("wait"), new(wrapperspb.StringValue))) != codes.DeadlineExceeded {
		t.Fatal("Go caller deadline ignored")
	}
	t.Log("grpc-go -> PHP grpc-timeout header observed; delayed reply returned status=4 to caller")
}
