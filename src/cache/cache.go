// Package cache provides namespaced Redis byte caches and expiring leases.
// The application owns the client. Use a synchronous client, not a pipeline.
package cache

import (
	"context"
	"crypto/rand"
	"errors"
	"regexp"
	"time"

	"github.com/redis/go-redis/v9"
)

var (
	ErrBusy        = errors.New("cache: lease already held")
	ErrLost        = errors.New("cache: lease expired or invalidated")
	errTTL         = errors.New("cache: TTL must be at least one millisecond")
	errKey         = errors.New("cache: empty key")
	validNamespace = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")
)

type Store struct {
	client redis.Cmdable
	prefix string
}

func New(client redis.Cmdable, namespace string) (*Store, error) {
	if client == nil || !validNamespace.MatchString(namespace) {
		return nil, errors.New("cache: invalid client or namespace")
	}
	return &Store{client, "hf:cache:{" + namespace + "}:"}, nil
}

// Get distinguishes a cached empty value from a miss and a backend error.
func (s *Store) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if key == "" {
		return nil, false, errKey
	}
	b, err := s.client.Get(ctx, s.prefix+"value:"+key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	return b, err == nil, err
}

func (s *Store) keys(key string) []string {
	return []string{s.prefix + "value:" + key, s.prefix + "fill:" + key}
}

// A normal write cancels any previous fill. A fill must still own its lease.
const put = `
if ARGV[3] ~= '' and redis.call('GET',KEYS[2]) ~= ARGV[3] then return 0 end
redis.call('SET',KEYS[1],ARGV[1],'PX',ARGV[2])
redis.call('DEL',KEYS[2])
return 1`

func (s *Store) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if key == "" {
		return errKey
	}
	if ttl < time.Millisecond {
		return errTTL
	}
	return s.client.Eval(ctx, put, s.keys(key), value, ttl.Milliseconds(), "").Err()
}

// Delete prevents an in-flight loader from repopulating the deleted value.
func (s *Store) Delete(ctx context.Context, key string) error {
	if key == "" {
		return errKey
	}
	return s.client.Del(ctx, s.keys(key)...).Err()
}

// Remember coalesces misses across clients for a 30-second lease. A late
// loader cannot write after a Set, Delete or lease takeover. Use a deadline
// and an idempotent loader. The callback must not wait on the same cache key.
func (s *Store) Remember(ctx context.Context, key string, ttl time.Duration, load func(context.Context) ([]byte, error)) ([]byte, error) {
	if key == "" {
		return nil, errKey
	}
	if ttl < time.Millisecond {
		return nil, errTTL
	}
	if load == nil {
		return nil, errors.New("cache: missing loader")
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if b, hit, err := s.Get(ctx, key); hit || err != nil {
			return b, err
		}
		lease, err := s.acquire(ctx, s.prefix+"fill:"+key, 30*time.Second)
		if errors.Is(err, ErrBusy) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(20 * time.Millisecond):
				continue
			}
		}
		if err != nil {
			return nil, err
		}
		// Best effort on loader failure, cancellation or panic. A failed
		// release cannot leave a permanent reservation.
		committed := false
		defer func() {
			if !committed {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
				defer cancel()
				_ = lease.Release(cleanup)
			}
		}()
		// Another writer may have completed between a miss and SET NX.
		if b, hit, err := s.Get(ctx, key); hit || err != nil {
			return b, err
		}
		b, err := load(ctx)
		if err != nil {
			return nil, err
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
}

// Lock is a single acquisition. It cannot be reused after release or expiry.
// It protects the Redis lease only, not writes to other systems.
type Lock struct {
	client     redis.Cmdable
	key, token string
}

func (s *Store) Acquire(ctx context.Context, key string, ttl time.Duration) (*Lock, error) {
	if key == "" {
		return nil, errKey
	}
	return s.acquire(ctx, s.prefix+"lock:"+key, ttl)
}

func (s *Store) acquire(ctx context.Context, key string, ttl time.Duration) (*Lock, error) {
	if ttl < time.Millisecond {
		return nil, errTTL
	}
	token := rand.Text()
	ok, err := s.client.SetNX(ctx, key, token, ttl).Result()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrBusy
	}
	return &Lock{s.client, key, token}, nil
}

const changeLease = `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
if ARGV[2] == '0' then return redis.call('DEL', KEYS[1]) end
return redis.call('PEXPIRE', KEYS[1], ARGV[2])`

func (l *Lock) change(ctx context.Context, ttl time.Duration) error {
	n, err := l.client.Eval(ctx, changeLease, []string{l.key}, l.token, ttl.Milliseconds()).Int64()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrLost
	}
	return nil
}

func (l *Lock) Renew(ctx context.Context, ttl time.Duration) error {
	if ttl < time.Millisecond {
		return errTTL
	}
	return l.change(ctx, ttl)
}

func (l *Lock) Release(ctx context.Context) error {
	return l.change(ctx, 0)
}
