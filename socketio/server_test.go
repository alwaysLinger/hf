package socketio

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ws "github.com/hyperf/hf/websocket"
	"github.com/redis/go-redis/v9"
)

func orders(s *Socket, event string, args []json.RawMessage) (any, error) {
	var room string
	if len(args) != 1 || json.Unmarshal(args[0], &room) != nil {
		return nil, ErrPacket
	}
	switch event {
	case "join":
		return "joined", s.Join(room)
	case "leave":
		s.Leave(room)
		return "left", nil
	case "paid":
		return "sent", s.Broadcast(room, "receipt", 42)
	}
	return nil, ErrPacket
}

func instance(t *testing.T, channel string) (*Server, string) {
	t.Helper()
	s := New(ws.Options{}, map[string]Handler{"/orders": orders, "/": orders})
	if channel != "" {
		db := redis.NewClient(&redis.Options{Addr: os.Getenv("M6_CONNECTION_REDIS")})
		t.Cleanup(func() { db.Close() })
		relay, err := ws.Subscribe(t.Context(), db, channel, s.Deliver, func(err error) { t.Error(err) })
		if err != nil {
			t.Fatal(err)
		}
		s.Publish = relay.Publish
		t.Cleanup(func() { relay.Close() })
	}
	srv := httptest.NewServer(s)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := s.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		srv.Close()
	})
	return s, srv.URL
}

func connect(t *testing.T, url string) *ws.Conn {
	t.Helper()
	c, err := ws.Dial(t.Context(), "ws"+strings.TrimPrefix(url, "http")+"/socket.io/?EIO=3&transport=websocket", nil, ws.Options{ReadTimeout: 4 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	m, err := c.Read()
	var open struct {
		Sid          string
		PingInterval int
		PingTimeout  int
	}
	if err != nil || !strings.HasPrefix(string(m.Data), "0") || json.Unmarshal(m.Data[1:], &open) != nil || open.Sid == "" || open.PingInterval == 0 || open.PingTimeout == 0 {
		t.Fatal(string(m.Data), err)
	}
	exchange(t, c, "", "40")
	return c
}

func exchange(t *testing.T, c *ws.Conn, in, want string) {
	t.Helper()
	if in != "" {
		if err := c.Write(ws.Message{Data: []byte(in)}); err != nil {
			t.Fatal(err)
		}
	}
	m, err := c.Read()
	if err != nil || string(m.Data) != want {
		t.Fatalf("%q => got %q %v, want %q", in, m.Data, err, want)
	}
}
func TestNamespaceRoomAndACK(t *testing.T) {
	s, url := instance(t, "")
	c := connect(t, url)
	exchange(t, c, "2probe", "3probe")
	exchange(t, c, "40/missing,", `44/missing,"Invalid namespace"`)
	exchange(t, c, "40/orders?foo=1,", "40/orders,")
	exchange(t, c, `42/orders,0["join","r"]`, `43/orders,0["joined"]`)
	// The default namespace has a distinct room with the same name.
	exchange(t, c, `421["paid","r"]`, `431["sent"]`)
	exchange(t, c, `42/orders,2["paid","r"]`, `42/orders,["receipt",42]`)
	exchange(t, c, "", `43/orders,2["sent"]`)
	exchange(t, c, `42/orders,3["leave","r"]`, `43/orders,3["left"]`)
	exchange(t, c, `42/orders,4["paid","r"]`, `43/orders,4["sent"]`)
	if err := c.Write(ws.Message{Data: []byte("41/orders,")}); err != nil {
		t.Fatal(err)
	}
	exchange(t, c, "2", "3")
	if err := s.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(s.rooms) != 0 {
		t.Fatalf("leaked %d rooms", len(s.rooms))
	}
	t.Log("EIO3 open, ping/pong, namespace isolation, join, broadcast, leave, ACK id 0, no room leaks")
}

func TestRejectProtocolMismatch(t *testing.T) {
	_, url := instance(t, "")
	for _, q := range []string{"EIO=4&transport=websocket", "EIO=3&transport=polling", "EIO=3&transport=websocket&sid=old"} {
		res, err := http.Get(url + "/socket.io/?" + q)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 400 {
			t.Fatal(q, res.Status)
		}
	}
	for _, packet := range []string{`42/orders,0["join","r"]`, "42[]", "42bad", "45", "4"} {
		c := connect(t, url)
		if err := c.Write(ws.Message{Data: []byte(packet)}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Read(); err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("packet %q: %v", packet, err)
		}
	}
}

func run(t *testing.T, exe string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, exe, args...).CombinedOutput()
	t.Log(strings.TrimSpace(string(output)))
	if err != nil || !strings.Contains(string(output), "INTEROP OK") {
		t.Fatalf("%s: %v", filepath.Base(exe), err)
	}
}

func TestLiveSocketIOClient(t *testing.T) {
	if os.Getenv("M6_CONNECTION_NODE") != "1" {
		t.Skip("run .github/checks/data/storage-connections.sh")
	}
	if os.Getenv("M6_CONNECTION_REDIS") == "" {
		t.Fatal("requires M6_CONNECTION_REDIS")
	}
	channel := "m6.io." + rand.Text()
	_, first := instance(t, channel)
	_, second := instance(t, channel)
	run(t, "node", "testdata/client.js", first, second)
}

func TestLiveHyperfClient(t *testing.T) {
	if os.Getenv("M6_CONNECTION_PHP") != "1" {
		t.Skip("run .github/checks/data/storage-connections.sh")
	}
	_, url := instance(t, "")
	run(t, filepath.Join(os.Getenv("HYPERF_PHP_HOME"), "bin/php"), "testdata/client.php", "ws"+strings.TrimPrefix(url, "http"))
}
