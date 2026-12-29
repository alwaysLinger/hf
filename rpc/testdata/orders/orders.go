// Package orders is a standalone consumer, built outside the framework module.
package orders

import (
	"context"

	"github.com/hyperf/hf/configcenter"
	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/rpc"
)

const (
	quote   = "/pricing/quote"
	reserve = "/pricing/reserve"
)

type order struct {
	ID     string `json:"id"`
	Amount string `json:"amount"`
}

type result struct {
	ID     string `json:"id"`
	Amount string `json:"amount"`
	Node   string `json:"node"`
}

type consumer struct {
	policy *policy
	client rpc.Client
	nodes  []discovery.Node
}

func (c consumer) submit(ctx context.Context, method string, input order) (string, result, error) {
	// A single immutable configuration snapshot and a copy of the client
	// belong to this operation. Later refreshes affect only new requests.
	version, attempts := c.policy.current()
	if version == "" {
		return "", result{}, configcenter.ErrInvalid
	}
	c.client.Policy.Attempts = attempts
	// Try the preferred provider first for each order. Concurrent retries
	// must not compete for one shared round-robin cursor.
	pool := discovery.New()
	if err := pool.Replace(c.nodes); err != nil {
		return version, result{}, err
	}
	reply, err := rpc.InvokeWithPool[order, result](ctx, &c.client, method, input, method == quote, pool, nil)
	return version, reply, err
}
