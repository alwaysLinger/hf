package redis

import (
	"context"
	"sync"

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
	return err != nil && (redis.HasErrorPrefix(err, "MOVED ") || redis.HasErrorPrefix(err, "ASK "))
}

type clusterHook struct{}

func (clusterHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (clusterHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		// Never split a MULTI/EXEC transaction into a subset of commands.
		if len(cmds) >= 2 && cmds[0].Name() == "multi" && cmds[len(cmds)-1].Name() == "exec" {
			return next(ctx, cmds)
		}
		batch := &pipelineAttempts{sent: make(map[redis.Cmder]bool, len(cmds))}
		for _, cmd := range cmds {
			batch.sent[cmd] = false
		}
		return next(context.WithValue(ctx, pipelineKey{}, batch), cmds)
	}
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

// A MOVED/ASK followed by an I/O failure can queue the redirected command
// twice: once on the target and again as part of the original batch. Nodes
// run concurrently, so claim each command before even reading its result.
// Only an explicit redirect releases that claim for a subsequent attempt.
type pipelineKey struct{}
type pipelineAttempts struct {
	mu   sync.Mutex
	sent map[redis.Cmder]bool
}

func (b *pipelineAttempts) claim(cmds []redis.Cmder) []redis.Cmder {
	b.mu.Lock()
	defer b.mu.Unlock()
	pending := cmds[:0]
	var asking redis.Cmder
	for _, cmd := range cmds {
		sent, original := b.sent[cmd]
		if sent {
			asking = nil
			continue
		}
		// go-redis prepends ASKING on the target. Never dispatch that
		// connection-scoped command alone, or follow ASK on the old node.
		if !original && cmd.Name() == "asking" {
			asking = cmd
			continue
		}
		if asking != nil {
			pending = append(pending, asking)
			asking = nil
		} else if redis.HasErrorPrefix(cmd.Err(), "ASK ") {
			continue
		}
		b.sent[cmd] = true
		pending = append(pending, cmd)
	}
	return pending
}

func (b *pipelineAttempts) process(ctx context.Context, cmds []redis.Cmder, next redis.ProcessPipelineHook) error {
	pending := b.claim(cmds)
	if len(pending) == 0 {
		return nil
	}
	for _, cmd := range pending {
		// go-redis only fills empty command errors on failed writes.
		if redirect(cmd.Err()) {
			cmd.SetErr(nil)
		}
	}
	err := next(ctx, pending)
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, cmd := range pending {
		if redirect(cmd.Err()) {
			b.sent[cmd] = false
		}
	}
	return err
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
		if b, ok := ctx.Value(pipelineKey{}).(*pipelineAttempts); ok {
			return b.process(ctx, cmds, next)
		}
		// A transaction can only be retried as a unit on a redirect.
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
