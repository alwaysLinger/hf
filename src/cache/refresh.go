package cache

import (
	"context"
	"crypto/rand"
	"errors"
	"time"
)

// Check freshness and reserve a refresh in a single Redis operation. A
// concurrent Remember, Set or Delete uses the same fill key and token.
const reserve = `
local v=redis.call('GET',KEYS[1])
if v then
    local remaining=redis.call('PTTL',KEYS[1])
    if remaining<0 or remaining>tonumber(ARGV[1]) then return {'hit',v} end
end
if redis.call('SET',KEYS[2],ARGV[2],'PX',30000,'NX') then
    if v then return {'refresh'} end
    return {'miss'}
end
if v then return {'hit',v} end
return {'wait'}`

// RememberAhead synchronously refreshes a hit when its remaining TTL is
// at most ahead. Other callers can still read the unexpired value. On refresh
// failure the current Redis value, if any, accompanies the loader error.
// A failed refresh never extends the old TTL. No background work is started.
func (s *Store) RememberAhead(ctx context.Context, key string, ttl, ahead time.Duration, load func(context.Context) ([]byte, error)) ([]byte, error) {
	if key == "" {
		return nil, errKey
	}
	if ttl < time.Millisecond {
		return nil, errTTL
	}
	if ahead < time.Millisecond || ahead.Milliseconds() >= ttl.Milliseconds() || load == nil {
		return nil, errors.New("cache: require loader and 1ms <= refresh window < TTL")
	}
	keys := s.keys(key)
	lease := &Lock{s.client, keys[1], rand.Text()}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		reply, err := s.client.Eval(ctx, reserve, keys, ahead.Milliseconds(), lease.token).StringSlice()
		if err != nil {
			return nil, err
		}
		switch {
		case len(reply) == 2 && reply[0] == "hit":
			return []byte(reply[1]), nil
		case len(reply) == 1 && reply[0] == "miss":
			return s.fill(ctx, key, ttl, lease, coldMiss, load)
		case len(reply) == 1 && reply[0] == "refresh":
			return s.fill(ctx, key, ttl, lease, warmRefresh, load)
		case len(reply) == 1 && reply[0] == "wait":
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		default:
			return nil, errors.New("cache: invalid reservation reply")
		}
	}
}

type fillMode int

const (
	recheckMiss fillMode = iota
	coldMiss
	warmRefresh
)

func (s *Store) fill(ctx context.Context, key string, ttl time.Duration, lease *Lock, mode fillMode, load func(context.Context) ([]byte, error)) ([]byte, error) {
	committed := false
	defer func() {
		if !committed {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			_ = lease.Release(cleanup)
		}
	}()
	if mode == recheckMiss {
		// Remember acquires its lease separately from the initial read.
		if b, hit, err := s.Get(ctx, key); hit || err != nil {
			return b, err
		}
	}
	b, err := load(ctx)
	if err != nil {
		if mode != warmRefresh || ctx.Err() != nil {
			return nil, err
		}
		// Never reuse the original hit: it may have expired or been deleted.
		current, _, readErr := s.Get(ctx, key)
		if readErr != nil {
			return nil, errors.Join(err, readErr)
		}
		return current, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	n, err := s.client.Eval(ctx, put, s.keys(key), b, ttl.Milliseconds(), lease.token).Int64()
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, ErrLost
	}
	committed = true
	return b, nil
}
