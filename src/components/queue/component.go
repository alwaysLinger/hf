// Package queue registers a typed job registry and a Redis Streams driver.
package queue

import (
	"errors"
	"strings"
	"time"

	"github.com/hyperf/hyperf-go/src/config"
	"github.com/hyperf/hyperf-go/src/queue"
	"github.com/hyperf/hyperf-go/src/queue/redisstream"
	"github.com/redis/go-redis/v9"
)

//hyperf:component
import _ "github.com/hyperf/hyperf-go/src/components/redis"

// HFConfigTemplate contains public, editable settings only.
const HFConfigTemplate = `{"group":"registry","idle":"30s"}`

//hyperf:config path=queue
func ConfigProvider() map[string]any {
	return map[string]any{"group": "registry", "idle": "30s"}
}

//hyperf:options queue
type Options struct {
	Group string        `config:"group"`
	Idle  time.Duration `config:"idle"`
}

//hyperf:provide
func Registry() *queue.Registry { return new(queue.Registry) }

//hyperf:provide
func Open(client *redis.Client, cfg *config.Repository, opts *Options) (*redisstream.Driver, func() error, error) {
	prefix, _ := cfg.Get("redis.prefix", nil).(string)
	if strings.TrimSpace(prefix) == "" || opts.Idle < 100*time.Millisecond {
		return nil, nil, errors.New("invalid queue configuration")
	}
	driver, err := redisstream.New(redisstream.Config{
		Client: client, Stream: prefix + ":registry|stream", Group: opts.Group, Idle: opts.Idle,
	})
	if err != nil {
		return nil, nil, err
	}
	return driver, driver.Close, nil
}
