// Package redisstream implements a Redis Streams consumer group for queue.Driver.
// It requires Redis 6.2+ and borrows its client's lifetime from the caller.
package redisstream

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/hyperf/hf/queue"
	"github.com/redis/go-redis/v9"
)

var ErrLost = errors.New("redisstream: delivery expired or belongs to another consumer")

type Config struct {
	Client        redis.UniversalClient
	Stream, Group string
	Idle          time.Duration // Time before another consumer may take over. Default 30s.
}
type Driver struct {
	cfg            Config
	exclusive      bool
	cleanup        bool
	active, closed atomic.Bool
}

var _ queue.Driver = (*Driver)(nil)

func New(c Config) (*Driver, error) {
	if c.Idle == 0 {
		c.Idle = 30 * time.Second
	}
	if c.Client == nil || strings.TrimSpace(c.Stream) == "" || strings.TrimSpace(c.Group) == "" || c.Idle < 100*time.Millisecond {
		return nil, errors.New("redisstream: missing client/stream/group or idle below 100ms")
	}
	c.Idle = c.Idle.Truncate(time.Millisecond) // Redis stores idle times in milliseconds.
	return &Driver{cfg: c}, nil
}

// NewExclusive is for a dedicated stream where exactly one group owns the
// entries. Successful acknowledgments remove consumed entries. Multiple
// consumers of that group are supported. Do not use for fan-out or archives.
func NewExclusive(c Config) (*Driver, error) {
	d, err := New(c)
	if err != nil {
		return nil, err
	}
	d.exclusive = true
	return d, nil
}

// NewExclusiveWithCleanup also retires each consumer on exit if it has no
// pending deliveries. Requires Redis 7+ and XGROUP DELCONSUMER in addition
// to NewExclusive permissions. Never reaps another process based on idle time.
func NewExclusiveWithCleanup(c Config) (*Driver, error) {
	d, err := NewExclusive(c)
	if err != nil {
		return nil, err
	}
	d.cleanup = true
	return d, nil
}

func (d *Driver) Close() error { d.closed.Store(true); return nil }
func (d *Driver) Publish(ctx context.Context, m queue.Message) error {
	if d.closed.Load() {
		return queue.ErrClosed
	}
	raw, e := queue.Encode(m)
	if e != nil {
		return e
	}
	return d.cfg.Client.XAdd(ctx, &redis.XAddArgs{Stream: d.cfg.Stream, Values: map[string]any{"message": raw}}).Err()
}

// Never acknowledge a delivery claimed by a successor. The lookup, renewal and
// acknowledgment must be atomic relative to XAUTOCLAIM.
var owned = redis.NewScript(`
local p=redis.call('XPENDING', KEYS[1],ARGV[1],ARGV[3],ARGV[3],1)
if #p~=1 or p[1][2]~=ARGV[2] or p[1][3]>=tonumber(ARGV[5]) then return 0 end
if ARGV[4]=='ack' then
    -- Never delete a delivery needed by another group. The normal driver
    -- does not require XINFO or XDEL privileges.
    local remove=ARGV[6]=='1' and #redis.call('XINFO','GROUPS',KEYS[1])==1
    -- Redis Lua does not undo an XACK on a subsequent ACL error. Check
    -- inside this script, even if permissions changed during the handler.
    if remove then
        if not redis.acl_check_cmd then
            -- On Redis 6.2, probe the reserved ID that XADD cannot create.
            redis.call('XDEL',KEYS[1],'0-0')
        elseif not redis.acl_check_cmd('XDEL',KEYS[1],ARGV[3]) then
            return redis.error_reply('NOPERM redisstream: XDEL required')
        end
    end
    local n=redis.call('XACK',KEYS[1],ARGV[1],ARGV[3])
    if n==1 and remove then redis.call('XDEL',KEYS[1],ARGV[3]) end
    return n
end
return #redis.call('XCLAIM',KEYS[1],ARGV[1],ARGV[2],0,ARGV[3],'JUSTID')
`)

func (d *Driver) action(ctx context.Context, owner, id, op string) error {
	c := d.cfg
	// A lease can expire before the next consumer claims the entry.
	// Check server-side idle time even when the owner still matches.
	args := []any{c.Group, owner, id, op, c.Idle.Milliseconds()}
	if d.exclusive && op == "ack" {
		args = append(args, "1")
	}
	n, err := owned.Run(ctx, c.Client, []string{c.Stream}, args...).Int()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrLost
	}
	return nil
}

// maintain cancels work independently of the Redis socket timeout. Each
// confirmed renewal starts a new conservative lease at the request start.
func (d *Driver) maintain(ctx context.Context, owner, id string, start time.Time, lost context.CancelCauseFunc) error {
	for {
		expiry := start.Add(d.cfg.Idle)
		guard := time.AfterFunc(time.Until(expiry), func() { lost(ErrLost) })
		next := time.NewTimer(time.Until(start.Add(d.cfg.Idle / 3)))
		select {
		case <-ctx.Done():
			next.Stop()
			if !guard.Stop() {
				return ErrLost
			}
			return nil
		case <-next.C:
		}
		start = time.Now()
		req, stop := context.WithDeadline(ctx, expiry)
		err := d.action(req, owner, id, "renew")
		stop()
		if !guard.Stop() || !time.Now().Before(expiry) {
			return ErrLost
		}
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return errors.Join(ErrLost, err)
		}
	}
}

func (d *Driver) deliver(ctx context.Context, owner string, item redis.XMessage, h queue.Handler) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, ok := item.Values["message"].(string)
	if !ok {
		return fmt.Errorf("%w: missing stream field on %s", queue.ErrInvalid, item.ID)
	}
	m, err := queue.Decode([]byte(raw))
	if err != nil {
		return fmt.Errorf("stream entry %s: %w", item.ID, err)
	}
	// XREADGROUP may have blocked before returning. Confirm current ownership
	// and start a fresh lease before allowing application code to run.
	start := time.Now()
	if err := d.action(ctx, owner, item.ID, "renew"); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if time.Since(start) >= d.cfg.Idle {
		return ErrLost
	}
	work, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	// Retain ownership until the handler exits, even during graceful shutdown.
	watch, stop := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan error, 1)
	go func() {
		e := d.maintain(watch, owner, item.ID, start, cancel)
		if e != nil {
			cancel(e)
		}
		done <- e
	}()
	defer stop()
	err = h(work, m)
	stop()
	if e := <-done; e != nil {
		return errors.Join(e, err)
	}
	if err != nil {
		return err
	}
	// A successful handler authorizes ACK even if shutdown raced its commit.
	ack, finish := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer finish()
	return d.action(ack, owner, item.ID, "ack")
}

// Verify the extra permissions before taking ownership. On exit never
// DELCONSUMER with a nonempty PEL: Redis would drop the pending references.
var consumer = redis.NewScript(`
if ARGV[3]=='check' then
    if not redis.acl_check_cmd then
        return redis.error_reply('ERR redisstream: consumer cleanup requires Redis 7 or later')
    end
    if not redis.acl_check_cmd('XGROUP','DELCONSUMER',KEYS[1],ARGV[1],ARGV[2])
        or not redis.acl_check_cmd('XINFO','GROUPS',KEYS[1])
        or not redis.acl_check_cmd('XACK',KEYS[1],ARGV[1],'0-0')
        or not redis.acl_check_cmd('XDEL',KEYS[1],'0-0') then
        return redis.error_reply('NOPERM redisstream: XINFO, XACK, XDEL and XGROUP DELCONSUMER required')
    end
    return 0
end
if #redis.call('XPENDING',KEYS[1],ARGV[1],'-','+',1,ARGV[2])~=0 then return 0 end
return redis.call('XGROUP','DELCONSUMER',KEYS[1],ARGV[1],ARGV[2])
`)

func (d *Driver) Consume(ctx context.Context, h queue.Handler) error {
	if d.closed.Load() {
		return queue.ErrClosed
	}
	if h == nil || !d.active.CompareAndSwap(false, true) {
		return errors.New("redisstream: missing handler or consumer busy")
	}
	defer d.active.Store(false)
	c := d.cfg
	if err := c.Client.XGroupCreateMkStream(ctx, c.Stream, c.Group, "0").Err(); err != nil && !redis.HasErrorPrefix(err, "BUSYGROUP") {
		return err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	return d.consume(ctx, h, "hf-"+hex.EncodeToString(nonce[:]))
}

func (d *Driver) consume(ctx context.Context, h queue.Handler, owner string) (err error) {
	c := d.cfg
	if d.cleanup {
		owner = "ephemeral-" + owner
		keys := []string{c.Stream}
		if err := consumer.Run(ctx, c.Client, keys, c.Group, owner, "check").Err(); err != nil {
			return err
		}
		defer func() {
			cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer stop()
			if e := consumer.Run(cleanup, c.Client, keys, c.Group, owner, "retire").Err(); e != nil {
				err = errors.Join(err, fmt.Errorf("redisstream: retire consumer: %w", e))
			}
		}()
	}
	cursor := "0-0"
	for ctx.Err() == nil {
		if d.closed.Load() {
			return queue.ErrClosed
		}
		pending, next, e := c.Client.XAutoClaim(ctx, &redis.XAutoClaimArgs{Stream: c.Stream, Group: c.Group, Consumer: owner, Start: cursor, Count: 1, MinIdle: c.Idle}).Result()
		if e != nil {
			return e
		}
		cursor = next
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(pending) > 0 {
			if e = d.deliver(ctx, owner, pending[0], h); e != nil {
				return e
			}
			continue
		}
		result, e := c.Client.XReadGroup(ctx, &redis.XReadGroupArgs{Group: c.Group, Consumer: owner, Count: 1, Block: 100 * time.Millisecond, Streams: []string{c.Stream, ">"}}).Result()
		if errors.Is(e, redis.Nil) {
			continue
		}
		if e != nil {
			return e
		}
		for _, s := range result {
			for _, item := range s.Messages {
				if e = d.deliver(ctx, owner, item, h); e != nil {
					return e
				}
			}
		}
	}
	return ctx.Err()
}
