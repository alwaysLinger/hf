// Package discovery manages service membership and request selection.
// A pool belongs to one service and is safe to share between goroutines.
package discovery

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Node struct {
	URL    string
	Weight int // zero selects the default weight of one
}

var ErrNoNodes = errors.New("discovery: no healthy nodes")
var ErrInvalid = errors.New("discovery: invalid configuration")

type Pool struct {
	mu              sync.Mutex
	nodes           []Node
	current         []int64
	total           int64
	issued, applied uint64
}

func New() *Pool { return &Pool{} }

func parseEndpoint(raw string) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") || strings.HasSuffix(u.Host, ":") {
		return nil, ErrInvalid
	}
	if p := u.Port(); p != "" {
		if port, e := strconv.ParseUint(p, 10, 16); e != nil || port == 0 {
			return nil, ErrInvalid
		}
	}
	return u, nil
}

// Replace commits a full, validated snapshot. An empty result drains the pool.
// Equal snapshots preserve the scheduling cursor across periodic refreshes.
func (p *Pool) Replace(nodes []Node) error {
	return p.apply(nodes, 0)
}

func (p *Pool) apply(nodes []Node, seq uint64) error {
	next := slices.Clone(nodes)
	seen := make(map[string]bool, len(next))
	var total int64
	for i := range next {
		n := &next[i]
		if _, e := parseEndpoint(n.URL); e != nil || n.Weight < 0 || n.Weight > 1000000 || seen[n.URL] {
			return fmt.Errorf("%w: node %d", ErrInvalid, i)
		}
		seen[n.URL] = true
		if n.Weight == 0 {
			n.Weight = 1
		}
		total += int64(n.Weight)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if seq == 0 {
		p.issued++
		seq = p.issued
	}
	// Request-scoped discovery can finish out of order. An earlier request
	// cannot restore a pool drained by a later successful lookup.
	if seq < p.applied {
		return nil
	}
	p.applied = seq
	if !slices.Equal(next, p.nodes) {
		p.nodes = next
		p.current = make([]int64, len(next))
		p.total = total
	}
	return nil
}

// Next uses smooth weighted round robin. Equal weights give ordinary round robin.
func (p *Pool) Next() (Node, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.nodes) == 0 {
		return Node{}, ErrNoNodes
	}
	best := 0
	for i, n := range p.nodes {
		p.current[i] += int64(n.Weight)
		if p.current[i] > p.current[best] {
			best = i
		}
	}
	p.current[best] -= p.total
	return p.nodes[best], nil
}

type Instance struct {
	Service, ID string
	Node        Node
}

type Resolver interface {
	Resolve(context.Context, string) ([]Node, error)
}
type Registry interface {
	Resolver
	Register(context.Context, Instance) error
	Deregister(context.Context, Instance) error
}

// Refresh retains the last snapshot on transport and protocol errors.
// Use a single source of updates for each pool.
func (p *Pool) Refresh(ctx context.Context, r Resolver, service string) error {
	if r == nil {
		return ErrInvalid
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	p.mu.Lock()
	p.issued++
	seq := p.issued
	p.mu.Unlock()
	nodes, e := r.Resolve(ctx, service)
	if e != nil {
		return e
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return p.apply(nodes, seq)
}

// Watch polls serially. It returns on the first error so the caller can apply
// its own retry and maximum-staleness policy. No background goroutine survives.
func (p *Pool) Watch(ctx context.Context, r Resolver, service string, interval time.Duration) error {
	if interval <= 0 {
		return ErrInvalid
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		if e := p.Refresh(ctx, r, service); e != nil {
			return e
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// Serve owns a registration until cancellation or heartbeat failure. The
// application owns its HTTP listener and must make it ready before this call.
func Serve(ctx context.Context, r Registry, v Instance) (err error) {
	if r == nil {
		return ErrInvalid
	}
	if e := r.Register(ctx, v); e != nil {
		return e
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer stop()
		err = errors.Join(err, r.Deregister(cleanup, v))
	}()
	if beater, ok := r.(interface {
		Heartbeat(context.Context, Instance) error
	}); ok {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-tick.C:
				if e := beater.Heartbeat(ctx, v); e != nil {
					return e
				}
			}
		}
	}
	<-ctx.Done()
	return ctx.Err()
}
