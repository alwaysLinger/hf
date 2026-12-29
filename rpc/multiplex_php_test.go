package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type phpMultiplexListener struct {
	net.Listener
	accepted int
}

func (l *phpMultiplexListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err == nil {
		l.accepted++
	}
	return conn, err
}

func TestHyperfMultiplexClient(t *testing.T) {
	if os.Getenv("M5_MULTIPLEX_SOCKET_SRC") == "" {
		t.Skip("requires the isolated Hyperf + multiplex/socket fixture")
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) || !filepath.IsAbs(os.Getenv("M5_MULTIPLEX_SRC")) || !filepath.IsAbs(os.Getenv("M5_MULTIPLEX_SOCKET_SRC")) {
		t.Fatal("expected absolute PHP and multiplex source paths")
	}
	s, err := NewMultiplexServer(8 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	// Only a real client timeout starts the slow call. Its arrival releases
	// the late reply, which tells PHP it can now issue the fast call.
	slowEntered, releaseSlow := make(chan struct{}), make(chan struct{})
	if err := s.Handle("/example/echo", func(ctx context.Context, r MultiplexRequest) (MultiplexResult, error) {
		var args []string
		var meta, extra map[string]string
		if json.Unmarshal(r.Data, &args) != nil || len(args) != 1 || json.Unmarshal(r.Context, &meta) != nil || json.Unmarshal(r.Extra, &extra) != nil || extra["from"] != "fixture" {
			return MultiplexResult{}, &Error{Code: InvalidParams, Message: "Unexpected request"}
		}
		var wait <-chan struct{}
		switch meta["trace"] {
		case "late":
			wait = slowEntered
		case "slow":
			if string(r.ID) != `"9007199254740993"` {
				return MultiplexResult{}, &Error{Code: InvalidParams, Message: "Expected exact string ID"}
			}
			close(slowEntered)
			wait = releaseSlow
		case "fast":
			if string(r.ID) != `"9007199254740995"` {
				return MultiplexResult{}, &Error{Code: InvalidParams, Message: "Expected exact string ID"}
			}
		case "recovery":
			close(releaseSlow)
		default:
			return MultiplexResult{}, &Error{Code: InvalidParams, Message: "Unexpected trace"}
		}
		if wait != nil {
			select {
			case <-wait:
			case <-ctx.Done():
				return MultiplexResult{}, ctx.Err()
			}
		}
		raw, err := json.Marshal(map[string]string{"trace": meta["trace"], "server": "go"})
		return MultiplexResult{Value: args[0], Context: raw}, err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Handle("/example/fail", func(_ context.Context, r MultiplexRequest) (MultiplexResult, error) {
		var meta map[string]string
		if json.Unmarshal(r.Context, &meta) != nil || meta["extra"] != "omit" {
			return MultiplexResult{}, &Error{Code: InvalidParams, Message: "Unexpected context"}
		}
		raw, err := json.Marshal(map[string]string{"trace": meta["trace"]})
		if err != nil {
			return MultiplexResult{}, err
		}
		return MultiplexResult{Context: raw}, &Error{Code: 404, Message: "Missing", Data: json.RawMessage(`{"reason":"absent"}`)}
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Handle("/example/nested", func(context.Context, MultiplexRequest) (MultiplexResult, error) {
		data := strings.Repeat("[", 510) + strings.Repeat("]", 510)
		return MultiplexResult{}, &Error{Code: 400, Message: "Too deep", Data: json.RawMessage(data)}
	}); err != nil {
		t.Fatal(err)
	}

	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	listener := &phpMultiplexListener{Listener: ln}
	done := make(chan error, 1)
	go func() { done <- s.ServeTCP(ctx, listener, 1, 2, 6*time.Second) }()
	cmd := exec.CommandContext(ctx, filepath.Join(home, "bin", "php"), "-d", "swoole.use_shortname=Off", "testdata/multiplex.php", strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("multiplex server did not stop")
	}
	if err != nil || string(out) != "multiplex.default concurrent OK\n" || listener.accepted != 1 {
		t.Fatalf("PHP client: %v, accepted %d connections\n%s", err, listener.accepted, out)
	}
	t.Log("Hyperf Client → ServeTCP: one connection, timeout and late reply, fast before slow, in-flight ping/pong, string IDs, scoped context, errors and recovery")
}
