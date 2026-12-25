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

//hyperf:options redis
type Options struct {
	Addr        string        `config:"addr"`
	Password    string        `config:"password"`
	Prefix      string        `config:"prefix"`
	DB          int           `config:"db"`
	DialTimeout time.Duration `config:"dial_timeout"`
}

//hyperf:provide
func Open(opts *Options) (*redis.Client, func() error, error) {
	host, port, err := net.SplitHostPort(opts.Addr)
	n, parseErr := strconv.ParseUint(port, 10, 16)
	if err != nil || host == "" || strings.ContainsAny(host, " \t\r\n/@") ||
		parseErr != nil || n == 0 || opts.DB < 0 || opts.DialTimeout <= 0 || strings.TrimSpace(opts.Prefix) == "" {
		return nil, nil, errors.New("invalid redis configuration")
	}
	rc := redis.NewClient(&redis.Options{
		Addr: opts.Addr, Password: opts.Password, DB: opts.DB,
		DialTimeout: opts.DialTimeout, ContextTimeoutEnabled: true,
	})
	return rc, rc.Close, nil
}
