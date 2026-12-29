package websocket

import (
	"context"
	"errors"
	"net/http"
	"time"

	ws "github.com/gorilla/websocket"
)

// Dial uses ctx for the upgrade only. Close the connection after use.
func Dial(ctx context.Context, url string, header http.Header, o Options) (*Conn, error) {
	raw, res, err := ws.DefaultDialer.DialContext(ctx, url, header)
	if err != nil {
		if res != nil {
			res.Body.Close()
		}
		return nil, err
	}
	return wrap(raw, o), nil
}

// Client consumes a stream with a bounded retry budget. OnOpen may subscribe
// again on each connection. Key optionally identifies duplicates across retries.
type Client struct {
	Options    Options
	Header     http.Header
	MaxRetries int
	RetryDelay time.Duration
	OnOpen     func(*Conn) error
	Key        func(Message) string
	History    int
}

func (c Client) Run(ctx context.Context, url string, consume func(Message) error) error {
	limit := c.History
	if limit <= 0 {
		limit = 1024
	}
	keys := make(map[string]bool)
	var entries []string
	delay := c.RetryDelay
	if delay <= 0 {
		delay = time.Second
	}
	handle := func(m Message) error {
		var key string
		if c.Key != nil {
			key = c.Key(m)
		}
		if key != "" && keys[key] {
			return nil
		}
		if err := consume(m); err != nil {
			return err
		}
		if key != "" {
			if len(entries) >= limit {
				delete(keys, entries[0])
				entries = entries[1:]
			}
			entries = append(entries, key)
			keys[key] = true
		}
		return nil
	}
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		conn, err := Dial(ctx, url, c.Header, c.Options)
		var terminal bool
		if err == nil {
			err, terminal = c.receive(ctx, conn, handle)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if terminal {
			return err
		}
		if ws.IsCloseError(err, ws.CloseNormalClosure) {
			return nil
		}
		if attempt >= c.MaxRetries || !retryable(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

func retryable(err error) bool {
	if errors.Is(err, ErrText) || errors.Is(err, ErrTooLarge) || errors.Is(err, ws.ErrBadHandshake) {
		return false
	}
	var closeErr *ws.CloseError
	if !errors.As(err, &closeErr) {
		return true
	}
	return ws.IsCloseError(err, ws.CloseGoingAway, ws.CloseAbnormalClosure, ws.CloseServiceRestart, ws.CloseTryAgainLater)
}

func (c Client) receive(ctx context.Context, conn *Conn, handle func(Message) error) (error, bool) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if c.OnOpen != nil {
		if err := c.OnOpen(conn); err != nil {
			return err, true
		}
	}
	for {
		m, err := conn.Read()
		if err != nil {
			return err, false
		}
		if err = handle(m); err != nil {
			return err, true
		}
	}
}
