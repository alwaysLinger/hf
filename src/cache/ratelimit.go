package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"
)

// Credits are measured in token-milliseconds. A full bucket costs limit*period
// credits. Perform the read, refill and debit atomically on the Redis clock.
const admitScript = `
local limit, period = tonumber(ARGV[1]), tonumber(ARGV[2])
local t = redis.call('TIME')
local now = t[1] * 1000 + math.floor(t[2] / 1000)
local capacity = limit * period
local credits = capacity
if redis.call('EXISTS', KEYS[1]) == 1 then
    local s = redis.call('HMGET', KEYS[1], 'limit', 'period', 'credits', 'at')
    local prior, at = tonumber(s[3]), tonumber(s[4])
    if s[1] ~= ARGV[1] or s[2] ~= ARGV[2] or not prior or not at or
       prior < 0 or prior > capacity or at > now then
        return redis.error_reply('invalid rate budget or clock')
    end
    credits = math.min(capacity, prior + math.min(period, now - at) * limit)
end
if credits < period then
    return math.ceil((period - credits) / limit)
end
redis.call('HSET', KEYS[1], 'limit', ARGV[1], 'period', ARGV[2],
    'credits', string.format('%.0f', credits - period), 'at', string.format('%.0f', now))
redis.call('PEXPIRE', KEYS[1], ARGV[2])
return 0
`

// RateLimit shares a per-subject token bucket across clients in one namespace.
// Use a dedicated namespace per policy and disable transparent command replay.
// Zero means admitted, a positive duration is the wait until the next token.
func (s *Store) RateLimit(limit int, period time.Duration) (func(context.Context, string) (time.Duration, error), error) {
	ms := period.Milliseconds()
	if s == nil || s.client == nil || limit < 1 || ms < 1 || period%time.Millisecond != 0 || int64(limit) > (1<<52)/ms {
		return nil, errors.New("cache: invalid rate budget")
	}
	return func(ctx context.Context, subject string) (time.Duration, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if subject == "" {
			return 0, errKey
		}
		hash := sha256.Sum256([]byte(subject))
		key := s.prefix + "rate:" + hex.EncodeToString(hash[:])
		wait, err := s.client.Eval(ctx, admitScript, []string{key}, limit, ms).Int64()
		if err != nil {
			return 0, err
		}
		return time.Duration(wait) * time.Millisecond, nil
	}, nil
}
