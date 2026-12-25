// Package sentry is an optional, bounded Sentry envelope transport for Hyperf.
// It does not install global handlers or read process-wide credentials.
package sentry

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var label = regexp.MustCompile("^[a-zA-Z0-9_.:-]{1,128}$")
var version = regexp.MustCompile("^[a-zA-Z0-9_@.+:-]{1,128}$")
var publicKey = regexp.MustCompile("^[a-zA-Z0-9_-]{1,128}$")
var projectPath = regexp.MustCompile("^(/[-a-zA-Z0-9_]+)*/[0-9]+$")

// Client owns a single sender. Never copy it after construction.
type Client struct {
	endpoint, key, environment, release string
	http                                *http.Client
	mu                                  sync.Mutex
	closed                              bool
	pending                             chan []byte
	done                                chan struct{}
	cancel                              context.CancelFunc
	sent, dropped                       atomic.Uint64
	diagnostics                         atomic.Pointer[Diagnostics]
}

// New accepts a public DSN, a deployment environment, a release and a bounded
// queue capacity. Only numeric loopback endpoints may use plaintext HTTP.
func New(dsn, environment, release string, capacity int) (*Client, error) {
	u, err := url.Parse(dsn)
	invalid := errors.New("sentry: invalid endpoint or configuration")
	if err != nil || u.Hostname() == "" || u.User == nil || !publicKey.MatchString(u.User.Username()) ||
		!projectPath.MatchString(u.Path) || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(dsn, "#") ||
		!label.MatchString(environment) || !version.MatchString(release) || capacity < 1 || capacity > 4096 {
		return nil, invalid
	}
	if _, secret := u.User.Password(); secret || strings.HasSuffix(u.Host, ":") ||
		(u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) {
		return nil, invalid
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return nil, invalid
		}
	}
	key := u.User.Username()
	u.User = nil
	i := strings.LastIndexByte(u.Path, '/')
	u.Path = u.Path[:i] + "/api" + u.Path[i:] + "/envelope/"
	ctx, cancel := context.WithCancel(context.Background())
	c := &Client{
		endpoint: u.String(), key: key, environment: environment, release: release,
		pending: make(chan []byte, capacity), done: make(chan struct{}), cancel: cancel,
		http: &http.Client{
			Transport:     &http.Transport{IdleConnTimeout: 30 * time.Second, MaxResponseHeaderBytes: 65536},
			Timeout:       3 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	go c.send(ctx)
	return c, nil
}

func uuid() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return hex.EncodeToString(b[:])
}

type object map[string]any

func (c *Client) enqueue(kind string, payload object) {
	payload["environment"] = c.environment
	payload["release"] = c.release
	header := object{"sent_at": time.Now().UTC()}
	if kind != "check_in" {
		id := uuid()
		header["event_id"] = id
		payload["event_id"] = id
		payload["platform"] = "go"
	}
	c.submit(header, object{"type": kind, "content_type": "application/json"}, payload)
}

func (c *Client) submit(header, item, payload object) {
	body, err := json.Marshal(payload)
	if err != nil || len(body) > 256<<10 {
		c.dropped.Add(1)
		return
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	_ = enc.Encode(header)
	item["length"] = len(body)
	_ = enc.Encode(item)
	buf.Write(body)
	buf.WriteByte('\n')
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		select {
		case c.pending <- buf.Bytes():
			return
		default:
		}
	}
	c.dropped.Add(1)
}

func cooldown(res *http.Response) time.Duration {
	var wait time.Duration
	// Conservatively pause the whole client when any category is limited.
	for _, field := range res.Header.Values("X-Sentry-Rate-Limits") {
		for _, limit := range strings.Split(field, ",") {
			seconds, _, _ := strings.Cut(strings.TrimSpace(limit), ":")
			if n, err := strconv.ParseFloat(seconds, 64); err == nil && n > 0 {
				wait = max(wait, time.Duration(min(n, 86400)*float64(time.Second)))
			}
		}
	}
	if res.StatusCode == 429 && wait == 0 {
		value := res.Header.Get("Retry-After")
		if n, err := strconv.ParseUint(value, 10, 32); err == nil {
			return time.Duration(min(n, 86400)) * time.Second
		}
		if t, err := http.ParseTime(value); err == nil {
			return max(0, time.Until(t))
		}
		return time.Minute
	}
	return wait
}

func (c *Client) send(ctx context.Context) {
	defer close(c.done)
	defer c.cancel()
	defer c.http.CloseIdleConnections()
	var resume time.Time
	for body := range c.pending {
		if ctx.Err() != nil || time.Now().Before(resume) {
			c.dropped.Add(1)
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
		if err != nil {
			c.dropped.Add(1)
			continue
		}
		req.Header.Set("Content-Type", "application/x-sentry-envelope")
		req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key="+c.key+", sentry_client=hyperf-go/1")
		res, err := c.http.Do(req)
		if err != nil {
			c.dropped.Add(1)
			continue
		}
		resume = time.Now().Add(cooldown(res))
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		res.Body.Close()
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			c.sent.Add(1)
		} else {
			c.dropped.Add(1)
		}
	}
}

// Stats counts acknowledged and discarded envelopes, excluding pending work.
func (c *Client) Stats() (sent, dropped uint64) {
	return c.sent.Load(), c.dropped.Load()
}

// Shutdown drains admitted events. Expiry cancels the sender and discards the
// remainder. Concurrent and subsequent callers may wait for its termination.
func (c *Client) Shutdown(ctx context.Context) error {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		close(c.pending)
	}
	c.mu.Unlock()
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		c.cancel()
		return ctx.Err()
	}
}
