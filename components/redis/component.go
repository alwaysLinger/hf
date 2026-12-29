// Package redis registers a shared Redis client without dialing at startup.
package redis

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// HFConfigTemplate contains public, editable settings only.
const HFConfigTemplate = `{"db":0,"dial_timeout":"2s"}`

//hyperf:config path=redis
func ConfigProvider() map[string]any {
	return map[string]any{
		"addr": "127.0.0.1:6379", "password": "", "prefix": "app",
		"db": 0, "dial_timeout": "2s",
	}
}

// ClientDefaults is mounted separately so previously generated applications
// can still strictly decode ConfigProvider into the original Options.
//
//hyperf:config path=redis
func ClientDefaults() map[string]any {
	return map[string]any{
		"mode": "standalone", "addrs": "", "username": "",
		"read_timeout": "0s", "write_timeout": "0s", "pool_size": 0, "max_retries": 0,
	}
}

// Options preserves the original standalone API, including positional literals.
type Options struct {
	Addr        string        `config:"addr"`
	Password    string        `config:"password"`
	Prefix      string        `config:"prefix"`
	DB          int           `config:"db"`
	DialTimeout time.Duration `config:"dial_timeout"`
}

// Open creates a standalone client using the original defaults.
func Open(opts *Options) (*redis.Client, func() error, error) {
	if opts == nil {
		return nil, nil, errConfig
	}
	return OpenClient(&ClientOptions{Addr: opts.Addr, Password: opts.Password, Prefix: opts.Prefix, DB: opts.DB, DialTimeout: opts.DialTimeout})
}

// StandaloneOptions keeps *Options available to existing application providers.
//
//hyperf:provide
func StandaloneOptions(o *ClientOptions) *Options {
	return &Options{Addr: o.Addr, Password: o.Password, Prefix: o.Prefix, DB: o.DB, DialTimeout: o.DialTimeout}
}

// ClientOptions configures a standalone or cluster client.
//
//hyperf:options redis
type ClientOptions struct {
	Mode         string        `config:"mode"`
	Addr         string        `config:"addr"`
	Addrs        string        `config:"addrs"` // Comma-separated cluster seeds, even for one seed.
	Username     string        `config:"username"`
	Password     string        `config:"password"`
	Prefix       string        `config:"prefix"`
	DB           int           `config:"db"`
	DialTimeout  time.Duration `config:"dial_timeout"`
	ReadTimeout  time.Duration `config:"read_timeout"`
	WriteTimeout time.Duration `config:"write_timeout"`
	PoolSize     int           `config:"pool_size"`
	MaxRetries   int           `config:"max_retries"` // Zero keeps driver defaults. -1 disables command replay.
}

var errConfig = errors.New("invalid redis configuration")

func validAddr(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	n, parseErr := strconv.ParseUint(port, 10, 16)
	return err == nil && host != "" && !strings.ContainsAny(host, " \t\r\n/@,") && parseErr == nil && n != 0
}

func (o *ClientOptions) valid() bool {
	return o != nil && o.DialTimeout > 0 && o.ReadTimeout >= 0 && o.WriteTimeout >= 0 &&
		o.PoolSize >= 0 && o.MaxRetries >= -1 && strings.TrimSpace(o.Prefix) != ""
}

// OpenClient is the standalone provider used by existing applications and queues.
//
//hyperf:provide
func OpenClient(opts *ClientOptions) (*redis.Client, func() error, error) {
	if !opts.valid() || (opts.Mode != "" && opts.Mode != "standalone") || opts.Addrs != "" || !validAddr(opts.Addr) || opts.DB < 0 {
		return nil, nil, errConfig
	}
	rc := redis.NewClient(&redis.Options{
		Addr: opts.Addr, Username: opts.Username, Password: opts.Password, DB: opts.DB,
		DialTimeout: opts.DialTimeout, ReadTimeout: opts.ReadTimeout, WriteTimeout: opts.WriteTimeout,
		PoolSize: opts.PoolSize, MaxRetries: opts.MaxRetries, ContextTimeoutEnabled: true,
	})
	return rc, rc.Close, nil
}

// OpenUniversal is an opt-in alternative to the standalone provider. The
// caller owns the returned client, including all cluster node pools.
func OpenUniversal(opts *ClientOptions) (redis.UniversalClient, func() error, error) {
	if opts == nil || opts.Mode != "cluster" {
		rc, closeClient, err := OpenClient(opts)
		if err != nil {
			return nil, nil, err
		}
		return rc, closeClient, nil
	}
	if !opts.valid() || opts.DB != 0 {
		return nil, nil, errConfig
	}
	seeds := strings.Split(opts.Addrs, ",")
	for i, addr := range seeds {
		seeds[i] = strings.TrimSpace(addr)
		if !validAddr(seeds[i]) {
			return nil, nil, errConfig
		}
	}
	rc := newClusterClient(&redis.ClusterOptions{
		Addrs: seeds, Username: opts.Username, Password: opts.Password,
		DialTimeout: opts.DialTimeout, ReadTimeout: opts.ReadTimeout, WriteTimeout: opts.WriteTimeout,
		PoolSize: opts.PoolSize, MaxRetries: opts.MaxRetries, ContextTimeoutEnabled: true,
	})
	return rc, rc.Close, nil
}
