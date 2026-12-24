package websocket_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	raw "github.com/gorilla/websocket"
	ws "github.com/huangdijia/hyperf-go/src/websocket"
	"github.com/redis/go-redis/v9"
)

func endpoint(t *testing.T, s http.Handler) string {
	t.Helper()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}
func dial(t *testing.T, url string, o ws.Options) *ws.Conn {
	t.Helper()
	if o.ReadTimeout == 0 {
		o.ReadTimeout = 4 * time.Second
	}
	c, err := ws.Dial(t.Context(), url, nil, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}
func read(t *testing.T, c *ws.Conn) ws.Message {
	t.Helper()
	m, err := c.Read()
	if err != nil {
		t.Fatal(err)
	}
	return m
}
func accept(_ *http.Request, c *ws.Conn) error {
	if err := c.Write(ws.Message{Data: []byte(c.ID())}); err != nil {
		return err
	}
	_, err := c.Read()
	return err
}

func TestConcurrentPushAndShutdown(t *testing.T) {
	s := ws.NewServer(ws.Options{}, accept)
	url := endpoint(t, s)
	c := dial(t, url, ws.Options{})
	id := string(read(t, c).Data)
	const writers = 32
	results := make(chan error, writers)
	for i := range writers {
		go func() { results <- s.Push(id, ws.Message{Binary: true, Data: []byte{byte(i), 0xff}}) }()
	}
	got := map[byte]bool{}
	for range writers {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
		m := read(t, c)
		if !m.Binary || len(m.Data) != 2 || m.Data[1] != 0xff {
			t.Fatalf("corrupt: %+v", m)
		}
		got[m.Data[0]] = true
	}
	if len(got) != writers {
		t.Fatal(got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(); !raw.IsCloseError(err, raw.CloseGoingAway) {
		t.Fatal(err)
	}
	if err := s.Push(id, ws.Message{}); !errors.Is(err, ws.ErrClosed) {
		t.Fatal(err)
	}
	if _, err := ws.Dial(ctx, url, nil, ws.Options{}); !errors.Is(err, raw.ErrBadHandshake) {
		t.Fatal(err)
	}
	t.Log("32 concurrent binary writes, close 1001, stale destination rejected, admission stopped")
}

func TestShutdownBounded(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{})
	s := ws.NewServer(ws.Options{}, func(r *http.Request, c *ws.Conn) error {
		close(entered)
		<-release
		return nil
	})
	dial(t, endpoint(t, s), ws.Options{})
	<-entered
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := s.Shutdown(ctx)
	close(release)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := s.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestLimitsAndOrigin(t *testing.T) {
	s := ws.NewServer(ws.Options{}, accept)
	url := endpoint(t, s)
	if _, err := ws.Dial(t.Context(), url, http.Header{"Origin": []string{"http://cross.invalid"}}, ws.Options{}); !errors.Is(err, raw.ErrBadHandshake) {
		t.Fatal(err)
	}
	c := dial(t, url, ws.Options{MaxBytes: 4})
	if err := c.Write(ws.Message{Data: []byte("12345")}); !errors.Is(err, ws.ErrTooLarge) {
		t.Fatal(err)
	}
	if err := c.Write(ws.Message{Data: []byte{255}}); !errors.Is(err, ws.ErrText) {
		t.Fatal(err)
	}
	if _, err := c.Read(); !errors.Is(err, ws.ErrTooLarge) {
		t.Fatal(err)
	}
}

func TestReconnectDeduplicatesAndStops(t *testing.T) {
	var opens atomic.Int32
	url := endpoint(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Order") != "42" || r.URL.Query().Get("shop") != "cn" {
			http.Error(w, "header", 400)
			return
		}
		var up raw.Upgrader
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		attempt := opens.Add(1)
		c.WriteMessage(raw.TextMessage, []byte("a"))
		if attempt == 1 {
			return
		} // abrupt EOF
		c.WriteMessage(raw.TextMessage, []byte("b"))
		c.WriteMessage(raw.CloseMessage, raw.FormatCloseMessage(raw.CloseNormalClosure, ""))
	}))
	client := ws.Client{MaxRetries: 2, RetryDelay: time.Millisecond, Key: func(m ws.Message) string { return string(m.Data) }, Header: http.Header{"X-Order": []string{"42"}}}
	var got []string
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := client.Run(ctx, url+"?shop=cn", func(m ws.Message) error { got = append(got, string(m.Data)); return nil })
	if err != nil || opens.Load() != 2 || !slices.Equal(got, []string{"a", "b"}) {
		t.Fatal(err, opens.Load(), got)
	}
	t.Logf("connections=%d input=[a a b] consumed=%v", opens.Load(), got)
}
func TestHeartbeatAndCancel(t *testing.T) {
	var pings atomic.Int32
	url := endpoint(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var up raw.Upgrader
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		pong := c.PingHandler()
		c.SetPingHandler(func(s string) error {
			if pings.Add(1) == 2 {
				if err := c.WriteMessage(raw.TextMessage, []byte("ready")); err != nil {
					return err
				}
			}
			return pong(s)
		})
		c.ReadMessage()
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	client := ws.Client{Options: ws.Options{Heartbeat: 10 * time.Millisecond}}
	got := ""
	err := client.Run(ctx, url, func(m ws.Message) error { got = string(m.Data); cancel(); return nil })
	if !errors.Is(err, context.Canceled) || pings.Load() < 2 || got != "ready" {
		t.Fatal(err, pings.Load(), got)
	}
}

func TestLiveRedisPush(t *testing.T) {
	addr := os.Getenv("M6_CONNECTION_REDIS")
	if addr == "" {
		t.Skip("set M6_CONNECTION_REDIS")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var relays []*ws.Relay
	var peers []*ws.Conn
	channel := "m6.ws." + rand.Text()
	for range 2 {
		s := ws.NewServer(ws.Options{}, accept)
		db := redis.NewClient(&redis.Options{Addr: addr})
		t.Cleanup(func() { db.Close() })
		relay, err := ws.Subscribe(ctx, db, channel, s.Push, func(err error) {
			if !errors.Is(err, ws.ErrClosed) {
				t.Error(err)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { relay.Close() })
		relays = append(relays, relay)
		peers = append(peers, dial(t, endpoint(t, s), ws.Options{}))
	}
	for i, c := range peers {
		id := string(read(t, c).Data)
		msg := fmt.Sprintf("to-%d", i)
		if err := relays[1-i].Publish(ctx, id, ws.Message{Data: []byte(msg)}); err != nil {
			t.Fatal(err)
		}
		if got := string(read(t, c).Data); got != msg {
			t.Fatal(got)
		}
	}
	t.Log("Redis Pub/Sub: independent servers with dedicated clients, 2 targeted pushes across nodes")
}

func TestRetryBudgetAndConsumerFailure(t *testing.T) {
	var total atomic.Int32
	url := endpoint(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var up raw.Upgrader
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		total.Add(1)
		c.WriteMessage(raw.TextMessage, []byte("repeat"))
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := ws.Client{MaxRetries: 2, RetryDelay: time.Millisecond}
	err := client.Run(ctx, url, func(m ws.Message) error { return nil })
	if !raw.IsCloseError(err, raw.CloseAbnormalClosure) || total.Load() != 3 {
		t.Fatal(err, total.Load())
	}
	failure := errors.New("consumer failed")
	err = client.Run(ctx, url, func(m ws.Message) error { return failure })
	if !errors.Is(err, failure) || total.Load() != 4 {
		t.Fatal(err, total.Load())
	}
}

func TestFragmentedInputIsBounded(t *testing.T) {
	observed := make(chan error, 1)
	s := ws.NewServer(ws.Options{MaxBytes: 1024}, func(_ *http.Request, c *ws.Conn) error {
		_, err := c.Read()
		observed <- err
		return err
	})
	d := raw.Dialer{WriteBufferSize: 512}
	c, _, err := d.DialContext(t.Context(), endpoint(t, s), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	out, err := c.NextWriter(raw.BinaryMessage)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err = out.Write(make([]byte, 400)); err != nil {
			t.Fatal(err)
		}
	}
	if err = out.Close(); err != nil {
		t.Fatal(err)
	}
	if err = <-observed; !errors.Is(err, ws.ErrTooLarge) {
		t.Fatal(err)
	}
	if _, _, err = c.ReadMessage(); !raw.IsCloseError(err, raw.CloseMessageTooBig) {
		t.Fatal(err)
	}
	t.Log("1200 bytes over fragmented input exceeds 1024-byte message limit, close 1009")
}
