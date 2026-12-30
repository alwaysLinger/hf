package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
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
	var echoes atomic.Int32
	if err := s.Handle("/example/echo", func(ctx context.Context, r MultiplexRequest) (MultiplexResult, error) {
		echoes.Add(1)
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
			s.BeginDrain()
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
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(out)
	// Release the slow call only once PHP has observed the refusal and a pong.
	if !lines.Scan() || lines.Text() != "drain rejected" {
		t.Errorf("missing PHP drain confirmation: %q", lines.Text())
		cancel()
	} else {
		select {
		case <-s.BeginDrain():
			t.Error("drain completed with a pending slow call")
		default:
		}
		close(releaseSlow)
	}
	if !lines.Scan() || lines.Text() != "multiplex.default concurrent OK" {
		t.Errorf("missing PHP completion: %q", lines.Text())
	}
	for lines.Scan() {
		t.Errorf("unexpected PHP output: %s", lines.Text())
	}
	err = cmd.Wait()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("multiplex server did not stop")
	}
	if err != nil || lines.Err() != nil || stderr.Len() != 0 || listener.accepted != 1 {
		t.Fatalf("PHP client: %v, scan: %v, accepted %d connections\n%s", err, lines.Err(), listener.accepted, stderr.String())
	}
	if got := echoes.Load(); got != 4 { // late, slow, fast, recovery
		t.Fatalf("expected four echo calls, got %d", got)
	}
	t.Log("Hyperf Client → ServeTCP: one connection, timeout and late reply, fast before slow, in-flight ping/pong, string IDs, scoped context, errors and recovery")
	t.Log("drain: PHP RequestException -32002, ping/pong before slow reply, 4 echo calls, no new handler entry")
}
