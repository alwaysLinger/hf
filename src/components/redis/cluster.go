package redis

import (
	"context"

	"github.com/redis/go-redis/v9"
)

// go-redis v9.17 uses the same outer loop for transport retries and slot
// redirects. Keep MaxRedirects intact and disable retries at both layers.
func newClusterClient(opts *redis.ClusterOptions) redis.UniversalClient {
	if opts.MaxRetries != -1 {
		return redis.NewClusterClient(opts)
	}
	opts.NewClient = func(o *redis.Options) *redis.Client {
		c := redis.NewClient(o)
		c.AddHook(nodeHook{})
		return c
	}
	c := redis.NewClusterClient(opts)
	c.AddHook(clusterHook{})
	return &noRetryCluster{c}
}

// Watch has a separate retry loop around the entire application callback.
// Allow redirects during WATCH, but keep callback errors outside that loop.
type noRetryCluster struct{ *redis.ClusterClient }

func (c *noRetryCluster) Watch(ctx context.Context, fn func(*redis.Tx) error, keys ...string) error {
	var result error
	err := c.ClusterClient.Watch(ctx, func(tx *redis.Tx) error {
		result = fn(tx)
		return nil
	}, keys...)
	if err != nil {
		return err
	}
	return result
}

// A node must not expose a retryable error to the routing loop. In
// particular, wrapping EOF with %w would still let go-redis retry it.
// Restore the original error at the public Process boundary.
type nodeFailure struct{ cause error }

func (nodeFailure) Error() string { return "redis: command failed without retry" }

func redirect(err error) bool {
	return redis.HasErrorPrefix(err, "MOVED ") || redis.HasErrorPrefix(err, "ASK ")
}

type clusterHook struct{}

func (clusterHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (clusterHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (clusterHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(context.WithValue(ctx, clusterHook{}, cmd), cmd)
		if failure, ok := err.(nodeFailure); ok {
			return failure.cause
		}
		return err
	}
}

type nodeHook struct{}

func (nodeHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (nodeHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		if err != nil && ctx.Value(clusterHook{}) == cmd && !redirect(err) {
			return nodeFailure{err}
		}
		return err
	}
}
func (nodeHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		// The router requeues the whole node batch on an I/O failure, even
		// commands whose replies already arrived. Preserve their original results.
		for _, cmd := range cmds {
			if err := cmd.Err(); err != nil && !redirect(err) {
				return err
			}
		}
		// A write failure on the next node must replace any previous redirect.
		// go-redis only fills empty command errors on failed writes.
		for _, cmd := range cmds {
			if cmd.Err() != nil {
				cmd.SetErr(nil)
			}
		}
		err := next(ctx, cmds)
		// ASK is implemented as a node pipeline of ASKING and the original
		// single command. Its result goes through the single-command loop.
		if err != nil && len(cmds) == 2 && ctx.Value(clusterHook{}) == cmds[1] && !redirect(err) {
			return nodeFailure{err}
		}
		return err
	}
}
