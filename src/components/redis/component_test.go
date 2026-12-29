package redis

import (
	"context"
	"errors"
	"io"
	"maps"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/src/config"
	"github.com/redis/go-redis/v9"
)

type pipeHook struct{ p *clusterPeer }

func (pipeHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook { return next }
func (pipeHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h pipeHook) DialHook(redis.DialHook) redis.DialHook {
	return func(context.Context, string, string) (net.Conn, error) {
		c, s := net.Pipe()
		go h.p.serve(s, clusterSeed)
		return c, nil
	}
}

func defaults(t *testing.T) *ClientOptions {
	t.Helper()
	raw := ConfigProvider()
	maps.Copy(raw, ClientDefaults())
	o, err := config.Decode[ClientOptions](config.New(map[string]any{"redis": raw}), "redis")
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestStandaloneLostReply(t *testing.T) {
	for _, tc := range []struct {
		retries    int
		drop, want int32
		wantErr    error
	}{
		{0, 1, 2, nil}, {0, -1, 4, io.EOF}, {-1, 1, 1, io.EOF}, {-1, -1, 1, io.EOF}, {1, -1, 2, io.EOF},
	} {
		o := defaults(t)
		o.MaxRetries = tc.retries
		c, closeClient, err := OpenClient(o)
		if err != nil {
			t.Fatal(err)
		}
		p := &clusterPeer{drop: tc.drop}
		c.AddHook(pipeHook{p})
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		value, err := c.Incr(ctx, "demo:counter").Result()
		cancel()
		if p.applied.Load() != tc.want || !errors.Is(err, tc.wantErr) || (err == nil && value != int64(tc.want)) {
			t.Errorf("retries=%d drop=%d got executions=%d value=%d err=%v", tc.retries, tc.drop, p.applied.Load(), value, err)
		}
		if err := closeClient(); err != nil {
			t.Error(err)
		}
		if err := c.Ping(t.Context()).Err(); !errors.Is(err, redis.ErrClosed) {
			t.Errorf("closed client: %v", err)
		}
	}
}

func TestOpenUniversal(t *testing.T) {
	o := defaults(t)
	c, closeClient, err := OpenUniversal(o)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.(*redis.Client); !ok {
		t.Fatalf("got %T", c)
	}
	closeClient()
	o.Mode = "cluster"
	o.Username, o.Password = "worker", "private"
	o.ReadTimeout, o.WriteTimeout = 4*time.Second, 5*time.Second
	o.PoolSize, o.MaxRetries = 7, -1
	for _, addrs := range []string{clusterSeed, clusterSeed + "," + clusterTarget} {
		o.Addrs = addrs
		c, closeClient, err := OpenUniversal(o)
		if err != nil {
			t.Fatal(err)
		}
		opts := c.(*noRetryCluster).Options()
		if !slices.Equal(opts.Addrs, strings.Split(addrs, ",")) || opts.Username != o.Username || opts.Password != o.Password || opts.MaxRetries != -1 ||
			opts.ReadTimeout != o.ReadTimeout || opts.WriteTimeout != o.WriteTimeout || opts.PoolSize != 7 || !opts.ContextTimeoutEnabled || opts.DialTimeout != o.DialTimeout {
			t.Fatal("wrong cluster options")
		}
		if err := closeClient(); err != nil {
			t.Error(err)
		}
	}
	if c, closeClient, err := OpenClient(o); err == nil || c != nil || closeClient != nil {
		t.Fatal("cluster must not supply a standalone client")
	}
}

func TestInvalidOptions(t *testing.T) {
	for _, bad := range []func(*ClientOptions){
		func(o *ClientOptions) { o.Mode = "typo" },
		func(o *ClientOptions) { o.Addrs = clusterSeed },
		func(o *ClientOptions) { o.MaxRetries = -2 },
		func(o *ClientOptions) { o.ReadTimeout = -1 },
		func(o *ClientOptions) { o.WriteTimeout = -1 },
		func(o *ClientOptions) { o.PoolSize = -1 },
		func(o *ClientOptions) { o.Mode = "cluster"; o.Addrs = clusterSeed; o.DB = 1 },
		func(o *ClientOptions) { o.Mode = "cluster"; o.Addrs = clusterSeed + ",private@bad:6379" },
		func(o *ClientOptions) { o.Mode = "cluster"; o.Addrs = clusterSeed + "," },
		func(o *ClientOptions) { o.Mode = "cluster"; o.Addrs = "" },
	} {
		o := defaults(t)
		o.Password = "private"
		bad(o)
		if c, closeClient, err := OpenUniversal(o); err == nil || c != nil || closeClient != nil || strings.Contains(err.Error(), "private") {
			t.Fatalf("validation returned %T, %v", c, err)
		}
	}
}

func TestExistingStandaloneProvider(t *testing.T) {
	opts, err := config.Decode[Options](config.New(map[string]any{"redis": ConfigProvider()}), "redis")
	if err != nil {
		t.Fatal(err)
	}
	if *opts != *StandaloneOptions(defaults(t)) {
		t.Fatal("standalone defaults changed")
	}
	c, closeClient, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer closeClient()
	if c.Options().MaxRetries != 3 || !c.Options().ContextTimeoutEnabled {
		t.Fatal("legacy defaults changed")
	}
}
