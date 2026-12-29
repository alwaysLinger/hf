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

func TestHyperfMultiplexClient(t *testing.T) {
	if os.Getenv("M5_MULTIPLEX_SOCKET_SRC") == "" {
		t.Skip("requires the isolated Hyperf + multiplex/socket fixture")
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) || !filepath.IsAbs(os.Getenv("M5_MULTIPLEX_SRC")) || !filepath.IsAbs(os.Getenv("M5_MULTIPLEX_SOCKET_SRC")) {
		t.Fatal("expected absolute PHP and multiplex source paths")
	}
	s, err := NewMultiplexServer(2 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Handle("/example/echo", func(ctx context.Context, r MultiplexRequest) (MultiplexResult, error) {
		var args []string
		var meta, extra map[string]string
		if json.Unmarshal(r.Data, &args) != nil || len(args) != 1 || json.Unmarshal(r.Context, &meta) != nil || meta["key"] != "value" || json.Unmarshal(r.Extra, &extra) != nil || extra["from"] != "fixture" {
			return MultiplexResult{}, &Error{Code: InvalidParams, Message: "Unexpected request"}
		}
		meta["server"] = "go"
		raw, err := json.Marshal(meta)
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
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.ServeTCP(ctx, ln, 1, 2, 6*time.Second) }()
	cmd := exec.CommandContext(ctx, filepath.Join(home, "bin", "php"), "-d", "swoole.use_shortname=Off", "testdata/multiplex.php", strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
	out, err := cmd.CombinedOutput()
	cancel()
	if err != nil || string(out) != "multiplex.default OK\n" {
		t.Errorf("PHP client: %v\n%s", err, out)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}
