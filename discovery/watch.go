package discovery

import (
	"context"
	"math"
	"net/url"
	"strconv"
	"time"
)

// Watch polls a Nacos service immediately, then waits interval after each
// successful refresh. Consecutive failures retain the last snapshot and wait
// 1, 2, 4, then 8 intervals between attempts. The optional synchronous onError
// must return promptly. Use Pool.SetMaxSnapshotAge to limit stale selection.
//
// Use one watcher per pool. Watch blocks until cancellation or invalid setup.
// The interval must be at least a millisecond and allow an eightfold delay.
func (n *Nacos) Watch(ctx context.Context, service string, pool *Pool, interval time.Duration, onError func(error)) error {
	if n == nil || n.config.Endpoint == "" || pool == nil || !namePattern.MatchString(service) {
		return ErrInvalid
	}
	if interval < time.Millisecond || interval > math.MaxInt64/8 {
		return ErrInvalid
	}

	var failures int
	for {
		err := pool.Refresh(ctx, n, service)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		delay := interval
		if err != nil {
			delay <<= failures
			failures = min(failures+1, 3)
			if onError != nil {
				onError(err)
			}
		} else {
			failures = 0
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// Watch keeps one pool in sync with a Consul service. The first lookup is
// immediate. Later lookups block for up to wait plus Consul jitter. The HTTP
// client timeout must exceed that interval. Invalid responses and transport
// failures retain the latest good pool and retry with capped backoff. An
// optional synchronous onError callback must return promptly. Watch returns
// on cancellation or invalid configuration. Use one watcher per pool.
func (c *Consul) Watch(ctx context.Context, service string, pool *Pool, wait time.Duration, onError func(error)) error {
	if pool == nil || !namePattern.MatchString(service) || wait < time.Millisecond || wait > 10*time.Minute || c.client.Timeout <= wait+wait/16 {
		return ErrInvalid
	}

	var index uint64
	var failures, burst int
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		start := time.Now()
		seq := pool.reserve()
		nodes, next, err := c.health(ctx, service, index, wait)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			err = pool.apply(nodes, seq)
		}
		var pause time.Duration
		if err != nil {
			// Force a fresh snapshot after errors. Blocking on the previous
			// index could delay recovery after an invalid response.
			index = 0
			pause = (100 * time.Millisecond) << min(failures, 4)
			failures++
			if onError != nil {
				onError(err)
			}
		} else {
			failures = 0
			// Snapshot restore can rewind the index. Re-read immediately
			// without an index; never block on an older, higher index.
			if next < index {
				index = 0
			} else {
				index = max(next, 1)
			}
			// Permit a burst of two immediate replies, then throttle a
			// churning or non-blocking endpoint to four requests per second.
			if time.Since(start) >= 250*time.Millisecond {
				burst = 0
			} else {
				burst++
				if burst > 2 {
					pause = 250 * time.Millisecond
				}
			}
		}
		if pause > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(pause):
			}
		}
	}
}

func (c *Consul) health(ctx context.Context, service string, index uint64, wait time.Duration) ([]Node, uint64, error) {
	params := url.Values{"passing": {"true"}}
	if index > 0 {
		params.Set("index", strconv.FormatUint(index, 10))
		params.Set("wait", wait.String())
	}
	raw, headers, err := c.requestHeaders(ctx, "GET", "/v1/health/service/"+service, params, nil)
	if err != nil {
		return nil, 0, err
	}
	values := headers.Values("X-Consul-Index")
	if len(values) != 1 {
		return nil, 0, ErrResponse
	}
	next, err := strconv.ParseUint(values[0], 10, 64)
	if err != nil {
		return nil, 0, ErrResponse
	}
	nodes, err := c.decodeHealth(raw)
	return nodes, next, err
}
