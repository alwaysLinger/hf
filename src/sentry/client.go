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

// Client owns a bounded delivery queue. Never copy it after construction.
type Client struct {
	environment, release     string
	request                  *http.Request
	http                     *http.Client
	mu                       sync.Mutex
	closed                   bool
	pending                  chan envelope
	outstanding, concurrency int
	resume                   time.Time
	done                     chan struct{}
	cancel                   context.CancelFunc
	sent                     uint64
	drops                    DropStats
	diagnostics              atomic.Pointer[Diagnostics]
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
	// All deliveries have the same validated endpoint and immutable headers.
	req, err := http.NewRequest(http.MethodPost, u.String(), nil)
	if err != nil {
		return nil, invalid
	}
	req.Header.Set("Content-Type", "application/x-sentry-envelope")
	req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key="+key+", sentry_client=hyperf-go/1")
	c := &Client{
		request: req, environment: environment, release: release,
		// The original budget is capacity waiting plus one in flight. Share
		// this limit across encoders and senders, even with parallel delivery.
		pending: make(chan envelope, capacity+1), done: make(chan struct{}), concurrency: 1,
		http: &http.Client{
			Transport:     &http.Transport{IdleConnTimeout: 30 * time.Second, MaxResponseHeaderBytes: 65536, MaxIdleConnsPerHost: 1},
			Timeout:       3 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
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
	if c.reserve(kind == "event") {
		c.encode(kind, payload)
	}
}

// encode and submit consume one reservation. Never hold the client lock
// while generating IDs, serializing an envelope or doing network I/O.
func (c *Client) encode(kind string, payload object) {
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
		c.complete(&c.drops.Encoding)
		return
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	_ = enc.Encode(header)
	item["length"] = len(body)
	_ = enc.Encode(item)
	buf.Write(body)
	buf.WriteByte('\n')
	// Each pending or still-encoding item owns a slot, so this cannot
	// block. The queue stays open until the final reservation is returned.
	c.pending <- envelope{body: buf.Bytes(), checkIn: item["type"] == "check_in"}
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

type envelope struct {
	body    []byte
	checkIn bool
}

// SetSendConcurrency sets the HTTP sender limit (1 to 32) before first use.
// The default is one (FIFO). With parallel delivery responses can arrive
// out of order. Monitor check-ins are still sent serially.
func (c *Client) SetSendConcurrency(n int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n < 1 || n > 32 || c.closed || c.cancel != nil {
		return errors.New("sentry: set concurrency to 1..32 before use")
	}
	// Keep one idle connection per effective sender between bursts.
	// Nothing can be using this private transport before first admission.
	c.concurrency = min(n, cap(c.pending))
	c.http.Transport.(*http.Transport).MaxIdleConnsPerHost = c.concurrency
	return nil
}

func (c *Client) reserve(exception bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	limit := cap(c.pending)
	if !exception {
		// Leave one slot for a fault even when capacity is one.
		limit--
	}
	switch {
	case c.closed:
		c.drops.Closed++
	case c.limited():
		c.drops.RateLimited++
	case c.outstanding >= limit:
		c.drops.QueueFull++
	default:
		if c.cancel == nil {
			ctx, cancel := context.WithCancel(context.Background())
			c.cancel = cancel
			go c.send(ctx)
		}
		c.outstanding++
		return true
	}
	return false
}

// limited is called with mu held, at admission and again before sending.
func (c *Client) limited() bool {
	return !c.resume.IsZero() && time.Now().Before(c.resume)
}

func (c *Client) complete(counter *uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	*counter++
	c.outstanding--
	if c.closed && c.outstanding == 0 {
		close(c.pending)
	}
}

func (c *Client) send(ctx context.Context) {
	defer close(c.done)
	defer c.cancel()
	defer c.http.CloseIdleConnections()
	var workers sync.WaitGroup
	var next sync.Mutex
	for range c.concurrency {
		workers.Go(func() {
			for {
				// Only senders take next. Keep a check-in pair ordered even
				// with multiple senders, without holding up producers.
				next.Lock()
				e, ok := <-c.pending
				if !ok {
					next.Unlock()
					return
				}
				if !e.checkIn {
					next.Unlock()
				}
				c.deliver(ctx, e.body)
				if e.checkIn {
					next.Unlock()
				}
			}
		})
	}
	workers.Wait()
}

func (c *Client) deliver(ctx context.Context, body []byte) {
	if ctx.Err() != nil {
		c.complete(&c.drops.Canceled)
		return
	}
	c.mu.Lock()
	limited := c.limited()
	c.mu.Unlock()
	if limited {
		c.complete(&c.drops.RateLimited)
		return
	}
	req := c.request.WithContext(ctx)
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			c.complete(&c.drops.Canceled)
		} else {
			c.complete(&c.drops.Transport)
		}
		return
	}
	if wait := cooldown(res); wait > 0 {
		until := time.Now().Add(wait)
		c.mu.Lock()
		if until.After(c.resume) {
			c.resume = until
		}
		c.mu.Unlock()
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	res.Body.Close()
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		c.complete(&c.sent)
	case res.StatusCode == http.StatusTooManyRequests:
		c.complete(&c.drops.RateLimited)
	default:
		c.complete(&c.drops.Rejected)
	}
}

// DropStats counts discarded envelopes by reason. Each discard is counted once.
type DropStats struct {
	Invalid     uint64 // Invalid fault or measurement.
	QueueFull   uint64 // No slot available for this kind of envelope.
	Encoding    uint64 // Serialization failed or the body exceeded 256 KiB.
	RateLimited uint64 // HTTP 429 or shared cooldown.
	Transport   uint64 // Request failed before a response was received.
	Rejected    uint64 // Other non-2xx response.
	Canceled    uint64 // Admitted work canceled by shutdown.
	Closed      uint64 // Admission after shutdown began.
}

func (c *Client) invalid() {
	c.mu.Lock()
	c.drops.Invalid++
	c.mu.Unlock()
}

// DropStats returns a snapshot of this client's cumulative discard counts.
func (c *Client) DropStats() DropStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.drops
}

// Stats counts acknowledged and discarded envelopes, excluding pending work.
func (c *Client) Stats() (sent, dropped uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.drops
	return c.sent, d.Invalid + d.QueueFull + d.Encoding + d.RateLimited + d.Transport + d.Rejected + d.Canceled + d.Closed
}

// Shutdown drains admitted events. Expiry cancels the senders and discards the
// remainder. Concurrent and subsequent callers may wait for their termination.
func (c *Client) Shutdown(ctx context.Context) error {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		if c.cancel == nil {
			close(c.done)
		} else if c.outstanding == 0 {
			close(c.pending)
		}
	}
	c.mu.Unlock()
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		if c.cancel != nil {
			c.cancel()
		}
		return ctx.Err()
	}
}
